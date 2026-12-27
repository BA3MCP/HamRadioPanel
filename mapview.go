// Copyright 2026 BA3MCP
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package main

// 「地图」页：显示服务器二维地图与所有气象卫星 SDR 站点。
//
// 数据来源是附属模组 hamradio_wxsat 导出的一份 JSON（panel-export.json），
// 里面既有地图 PNG 也有一串站点坐标。面板不自己读 region 文件，也不做音频解码：
// 点站点上的「监听」只是把一条服务器指令发给模组（模板可在界面上改）。

import (
	"encoding/json"
	"fmt"
	"image"
	_ "image/png"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"unsafe"
)

var (
	pBeginPaint   = user32.NewProc("BeginPaint")
	pEndPaint     = user32.NewProc("EndPaint")
	pGetDC        = user32.NewProc("GetDC")
	pReleaseDC    = user32.NewProc("ReleaseDC")
	pInvalidate   = user32.NewProc("InvalidateRect")
	pSetTextColor = gdi32.NewProc("SetTextColor")
	pSetBkMode    = gdi32.NewProc("SetBkMode")
	pTextOut      = gdi32.NewProc("TextOutW")
	pCreateBrush  = gdi32.NewProc("CreateSolidBrush")
	pCreatePen    = gdi32.NewProc("CreatePen")
	pSelectObject = gdi32.NewProc("SelectObject")
	pDeleteObject = gdi32.NewProc("DeleteObject")
	pRectangle    = gdi32.NewProc("Rectangle")
	pEllipse      = gdi32.NewProc("Ellipse")
	pMoveTo       = gdi32.NewProc("MoveToEx")
	pLineTo       = gdi32.NewProc("LineTo")
	pStretchDIB   = gdi32.NewProc("StretchDIBits")
)

const (
	psSolid    = 0
	transparent = 1
	ropSrcCopy = 0x00CC0020
	wxModID    = "hamradio_wxsat"
	mapX       = 20
	mapY       = 60
	mapW       = 620
	mapH       = 470
	pageMap    = 5
)

type wxStation struct {
	ID        string  `json:"id"`
	Name      string  `json:"name"`
	X         float64 `json:"x"`
	Z         float64 `json:"z"`
	Y         float64 `json:"y"`
	Dimension string  `json:"dimension"`
	Satellite string  `json:"satellite"`
	FreqHz    float64 `json:"freqHz"`
	Gain      int     `json:"gain"`
	State     string  `json:"state"`
	Player    string  `json:"player"`
}

type wxExport struct {
	Updated   string  `json:"updated"`
	Dimension string  `json:"dimension"`
	MapPng    string  `json:"mapPng"`
	Bounds    struct {
		X0 float64 `json:"x0"`
		Z0 float64 `json:"z0"`
		X1 float64 `json:"x1"`
		Z1 float64 `json:"z1"`
	} `json:"bounds"`
	Stations []wxStation `json:"stations"`
}

type paintStruct struct {
	hdc      syscall.Handle
	fErase   int32
	rcPaint  struct{ L, T, R, B int32 }
	fRestore int32
	fIncUpd  int32
	reserved [32]byte
}

type drawItemStruct struct {
	CtlType    uint32
	CtlID      uint32
	ItemID     uint32
	ItemAction uint32
	ItemState  uint32
	_          uint32
	HwndItem   syscall.Handle
	HDC        syscall.Handle
	RcItem     struct{ L, T, R, B int32 }
	ItemData   uintptr
}

type bitmapInfoHeader struct {
	size          uint32
	width         int32
	height        int32
	planes        uint16
	bitCount      uint16
	compression   uint32
	sizeImage     uint32
	xPelsPerMeter int32
	yPelsPerMeter int32
	clrUsed       uint32
	clrImportant  uint32
}

// 每个站点在地图上的位置用世界坐标换算；地图 PNG 如果没有，就画坐标网格。
func (u *ui) wxExportPath() string {
	cands := []string{
		filepath.Join(u.app.base, "config", "hamradio-wxsat", "panel-export.json"),
		filepath.Join(u.app.base, "config", wxModID, "panel-export.json"),
		filepath.Join(u.app.base, "panel-export.json"),
		filepath.Join(u.app.base, "wxsat-export.json"),
	}
	for _, c := range cands {
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			return c
		}
	}
	return ""
}

// hasWxsat 检测服务器 mods 里有没有这个附属。
func (u *ui) hasWxsat() bool {
	for _, m := range u.app.modsList() {
		if m.ID == wxModID || strings.Contains(strings.ToLower(m.File), "wxsat") {
			return true
		}
	}
	return false
}

func (u *ui) refreshMap() {
	u.wxDetected = u.hasWxsat()
	u.wxStations = nil
	u.wxSel = -1
	u.wxErr = ""

	path := u.wxExportPath()
	if path == "" {
		if u.wxDetected {
			u.wxErr = "已检测到 " + wxModID + "，但还没有 panel-export.json。\n进一次存档让模组导出，或把导出的文件放到 config/" + wxModID + "/。"
		} else {
			u.wxErr = "未检测到气象卫星附属（" + wxModID + "），本页暂不可用。"
		}
	} else {
		raw, err := os.ReadFile(path)
		if err != nil {
			u.wxErr = "读取导出文件失败：" + err.Error()
		} else {
			var ex wxExport
			if err := json.Unmarshal(raw, &ex); err != nil {
				u.wxErr = "导出文件不是合法 JSON：" + err.Error()
			} else {
				u.wx = ex
				u.wxStations = ex.Stations
				u.wxPath = path
				u.wxLoaded = true
				// 地图 PNG
				png := ex.MapPng
				if png != "" && !filepath.IsAbs(png) {
					png = filepath.Join(filepath.Dir(path), png)
				}
				if png != "" {
					sig := png
					if st, err := os.Stat(png); err == nil {
						sig = fmt.Sprintf("%s|%d|%d", png, st.Size(), st.ModTime().UnixNano())
					}
					if sig != u.wxPngSig {
						u.wxImgBGRA = nil
						if f, err := os.Open(png); err == nil {
							if img, _, err := image.Decode(f); err == nil {
								u.wxImgBGRA, u.wxImgW, u.wxImgH = toBGRA(img)
								u.wxPngSig = sig
							}
							f.Close()
						}
					}
				}
			}
		}
	}

	// 站点列表
	listReset(u.hWxList)
	if len(u.wxStations) == 0 {
		listAdd(u.hWxList, "（没有站点数据）")
	} else {
		sort.SliceStable(u.wxStations, func(i, j int) bool { return u.wxStations[i].Name < u.wxStations[j].Name })
		for _, s := range u.wxStations {
			st := s.State
			if st == "" {
				st = "-"
			}
			listAdd(u.hWxList, fmt.Sprintf("%s　%s　%s", s.Name, s.Satellite, st))
		}
	}

	if !u.wxDetected && u.wxErr == "" {
		u.wxErr = "未检测到气象卫星附属（" + wxModID + "），本页数据只读。"
	}

	// 没检测到就置灰按钮
	enable(u.hWxListen, u.wxDetected && u.wxLoaded && len(u.wxStations) > 0)
	enable(u.hWxList, u.wxLoaded)
	enable(u.hWxOpen, u.wxLoaded)

	info := ""
	if u.wxLoaded {
		info = fmt.Sprintf("导出文件：%s\n更新时间：%s\n站点：%d 个\n地图：", u.wxPath, u.wx.Updated, len(u.wxStations))
		if u.wxImgBGRA != nil {
			info += fmt.Sprintf("PNG %d×%d", u.wxImgW, u.wxImgH)
		} else {
			info += "无（按 bounds 画网格）"
		}
		if u.wx.Bounds.X1 > u.wx.Bounds.X0 {
			info += fmt.Sprintf("\n范围：X %.0f~%.0f，Z %.0f~%.0f", u.wx.Bounds.X0, u.wx.Bounds.X1, u.wx.Bounds.Z0, u.wx.Bounds.Z1)
		}
		if u.wxErr != "" {
			info += "\n" + u.wxErr
		}
	} else {
		info = u.wxErr
	}
	setText(u.hWxInfo, info)
	setText(u.hWxStatus, wxStatusLine(u))
	u.repaintMap()
}

func wxStatusLine(u *ui) string {
	if !u.wxDetected {
		return "附属未安装：站点与监听功能已置灰"
	}
	if !u.wxLoaded {
		return "附属已安装，等待导出数据（点「刷新」重新读取）"
	}
	return fmt.Sprintf("附属 %s 已就绪　地图 %s", wxModID, filepath.Base(u.wxPath))
}

func (u *ui) repaintMap() {
	if u.hMap != 0 {
		pInvalidate.Call(uintptr(u.hMap), 0, 1)
	}
}

// toBGRA 把任意 PNG 转成 32 位 BGRA 顶朝下的像素缓冲。
func toBGRA(img image.Image) ([]byte, int, int) {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	out := make([]byte, w*h*4)
	i := 0
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			cr, cg, cb, ca := img.At(x, y).RGBA()
			out[i+0] = byte(cb >> 8)
			out[i+1] = byte(cg >> 8)
			out[i+2] = byte(cr >> 8)
			out[i+3] = byte(ca >> 8)
			i += 4
		}
	}
	return out, w, h
}

func (u *ui) plotPoint(s wxStation) (int, int, bool) {
	bd := u.wx.Bounds
	if bd.X1 <= bd.X0 || bd.Z1 <= bd.Z0 {
		return 0, 0, false
	}
	fx := (s.X - bd.X0) / (bd.X1 - bd.X0)
	fz := (s.Z - bd.Z0) / (bd.Z1 - bd.Z0)
	if fx < -0.02 || fx > 1.02 || fz < -0.02 || fz > 1.02 {
		return 0, 0, false
	}
	// MC 里北是 -Z，Z 越小越靠上
	px := int(fx * float64(mapW))
	py := int(fz * float64(mapH))
	return px, py, true
}

func gdiBrush(rgb uint32) uintptr {
	b, _, _ := pCreateBrush.Call(uintptr(rgb))
	return b
}

func gdiPen(rgb uint32, w int) uintptr {
	p, _, _ := pCreatePen.Call(psSolid, uintptr(w), uintptr(rgb))
	return p
}

func fill(hdc syscall.Handle, x, y, w, h int, rgb uint32) {
	b := gdiBrush(rgb)
	old, _, _ := pSelectObject.Call(uintptr(hdc), b)
	pRectangle.Call(uintptr(hdc), uintptr(x), uintptr(y), uintptr(x+w), uintptr(y+h))
	pSelectObject.Call(uintptr(hdc), old)
	pDeleteObject.Call(b)
}

func dot(hdc syscall.Handle, cx, cy, r int, fillRGB, ringRGB uint32) {
	b := gdiBrush(fillRGB)
	pen := gdiPen(ringRGB, 2)
	ob, _, _ := pSelectObject.Call(uintptr(hdc), b)
	op, _, _ := pSelectObject.Call(uintptr(hdc), pen)
	pEllipse.Call(uintptr(hdc), uintptr(cx-r), uintptr(cy-r), uintptr(cx+r), uintptr(cy+r))
	pSelectObject.Call(uintptr(hdc), ob)
	pSelectObject.Call(uintptr(hdc), op)
	pDeleteObject.Call(b)
	pDeleteObject.Call(pen)
}

func drawText(hdc syscall.Handle, x, y int, s string, rgb uint32, bgColor uint32) {
	pSetTextColor.Call(uintptr(hdc), uintptr(rgb))
	if bgColor != 0xFFFFFFFF {
		pSetBkMode.Call(uintptr(hdc), 2) // OPAQUE
		b := gdiBrush(bgColor)
		old, _, _ := pSelectObject.Call(uintptr(hdc), b)
		// 先量高度：直接画个底色条
		pTextOut.Call(uintptr(hdc), uintptr(x), uintptr(y), uintptr(unsafe.Pointer(utf16(s))), uintptr(len([]rune(s))))
		pSelectObject.Call(uintptr(hdc), old)
		pDeleteObject.Call(b)
		return
	}
	pSetBkMode.Call(uintptr(hdc), transparent)
	// 先量高度：直接画个底色条
	pTextOut.Call(uintptr(hdc), uintptr(x), uintptr(y), uintptr(unsafe.Pointer(utf16(s))), uintptr(len([]rune(s))))
}

func hline(hdc syscall.Handle, x1, y1, x2, y2 int) {
	pMoveTo.Call(uintptr(hdc), uintptr(x1), uintptr(y1), 0)
	pLineTo.Call(uintptr(hdc), uintptr(x2), uintptr(y2))
}

// paintMap 是「地图」页的绘制：PNG 底图（没有就画网格）+ 站点圆点。
func (u *ui) paintMap(hdc syscall.Handle) {
	fill(hdc, 0, 0, mapW, mapH, 0x1B1B1B) // 深底色

	if u.wxImgBGRA != nil {
		var bi bitmapInfoHeader
		bi.size = uint32(unsafe.Sizeof(bi))
		bi.width = int32(u.wxImgW)
		bi.height = -int32(u.wxImgH)
		bi.planes = 1
		bi.bitCount = 32
		bi.compression = 0
		bi.sizeImage = uint32(len(u.wxImgBGRA))
		pStretchDIB.Call(uintptr(hdc), 0, 0, uintptr(mapW), uintptr(mapH),
			0, 0, uintptr(u.wxImgW), uintptr(u.wxImgH), uintptr(unsafe.Pointer(&u.wxImgBGRA[0])),
			uintptr(unsafe.Pointer(&bi)), 0, ropSrcCopy)
	} else {
		pen := gdiPen(0x3A3A3A, 1)
		op, _, _ := pSelectObject.Call(uintptr(hdc), pen)
		for i := 0; i <= 8; i++ {
			x := mapW / 8 * i
			hline(hdc, x, 0, x, mapH)
			y := mapH / 8 * i
			hline(hdc, 0, y, mapW, y)
		}
		pSelectObject.Call(uintptr(hdc), op)
		pDeleteObject.Call(pen)

		bd := u.wx.Bounds
		if bd.X1 > bd.X0 {
			step := (bd.X1 - bd.X0) / 8
			for i := 0; i <= 8; i++ {
				lbl := fmt.Sprintf("%.0f", bd.X0+step*float64(i))
				drawText(hdc, mapW/8*i+2, 2, lbl, 0x777777, 0xFFFFFFFF)
			}
		}
		if u.wxLoaded {
			drawText(hdc, 6, 6, "无底图：按 bounds 坐标网格", 0xAAAAAA, 0xFFFFFFFF)
		}
	}

	if !u.wxLoaded {
		msg := "未加载数据"
		if u.wxErr != "" {
			msg = "未加载数据（见右侧说明）"
		}
		drawText(hdc, 16, mapH/2-8, msg, 0xDDDDDD, 0xFFFFFFFF)
		return
	}

	for i, s := range u.wxStations {
		px, py, ok := u.plotPoint(s)
		if !ok {
			continue
		}
		col := uint32(0x24B04A) // 绿色：待命
		switch s.State {
		case "streaming", "recording", "rx":
			col = 0x2E5BFF
		case "offline", "off":
			col = 0x888888
		}
		if i == u.wxSel {
			dot(hdc, px, py, 9, 0xFFD34E, 0xFFFFFF)
		} else {
			dot(hdc, px, py, 6, col, 0xFFFFFF)
		}
		if i == u.wxSel {
			drawText(hdc, px+12, py-8, s.Name, 0xFFFFFF, 0x101010)
		}
	}

	// 边框
	pen := gdiPen(0x555555, 1)
	op, _, _ := pSelectObject.Call(uintptr(hdc), pen)
	hline(hdc, 0, 0, mapW, 0)
	hline(hdc, mapW, 0, mapW, mapH)
	hline(hdc, mapW, mapH, 0, mapH)
	hline(hdc, 0, mapH, 0, 0)
	pSelectObject.Call(uintptr(hdc), op)
	pDeleteObject.Call(pen)
}

// mapClick 把点击换算成选中的站点。
func (u *ui) mapClick(x, y int) {
	if x < mapX || x > mapX+mapW || y < mapY || y > mapY+mapH {
		return
	}
	x -= mapX
	y -= mapY
	best, bestD := -1, 1<<30
	for i, s := range u.wxStations {
		px, py, ok := u.plotPoint(s)
		if !ok {
			continue
		}
		d := (px-x)*(px-x) + (py-y)*(py-y)
		if d < bestD {
			best, bestD = i, d
		}
	}
	if best >= 0 && bestD <= 18*18 {
		u.wxSel = best
		listSel(u.hWxList, best)
		u.showWxStation()
		u.repaintMap()
	}
}

func (u *ui) showWxStation() {
	i := u.wxSel
	if i < 0 || i >= len(u.wxStations) {
		return
	}
	s := u.wxStations[i]
	freq := ""
	if s.FreqHz > 0 {
		freq = fmt.Sprintf("%.4f MHz", s.FreqHz/1e6)
	}
	txt := fmt.Sprintf("站点：%s\nID：%s\n坐标：X %.1f  Z %.1f  Y %.0f\n维度：%s\n卫星：%s\n频率：%s\n增益：%d\n状态：%s\n操作员：%s",
		s.Name, s.ID, s.X, s.Z, s.Y, s.Dimension, s.Satellite, freq, s.Gain, s.State, s.Player)
	setText(u.hWxInfo, txt)
}

// listenStation 发一条指令给模组，把该站点的解调音频交给指定玩家。
func (u *ui) listenStation() {
	if !u.wxDetected {
		msgBox(u.hwnd, "不可用", "服务器里没有 "+wxModID+"，无法监听。", mbIconWarning)
		return
	}
	i := u.wxSel
	if i < 0 || i >= len(u.wxStations) {
		msgBox(u.hwnd, "先选站点", "在左边地图或列表里点一个站点。", mbIconWarning)
		return
	}
	tpl := strings.TrimSpace(getText(u.hWxCmd))
	if tpl == "" {
		tpl = "wxsat listen {station}"
	}
	cmd := strings.ReplaceAll(tpl, "{station}", u.wxStations[i].ID)
	cmd = strings.ReplaceAll(cmd, "{name}", u.wxStations[i].Name)
	out, err := u.app.exec(cmd, "panel")
	if err != nil {
		u.app.log.add("[wxsat] 监听指令失败：" + err.Error())
		msgBox(u.hwnd, "指令失败", err.Error()+"\n（服务器没开或未启用 RCON）", mbIconError)
		return
	}
	u.app.log.add("[wxsat] " + cmd + " → " + strings.TrimSpace(out))
}

func (u *ui) saveListenTemplate() {
	tpl := strings.TrimSpace(getText(u.hWxCmd))
	u.app.mu.Lock()
	u.app.state.ListenCommand = tpl
	u.app.mu.Unlock()
	u.app.saveState()
	msgBox(u.hwnd, "已保存", "监听指令模板已写入 panel-state.json。", mbIconInfo)
}
