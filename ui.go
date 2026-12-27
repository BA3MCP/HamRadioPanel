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

// 窗口层：把原来 web 界面的五个页签原样搬到原生 Win32 控件上。
// 逻辑全部复用 app.go / proc.go / files.go 等方法，这里只负责摆放控件和转发点击。

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

const (
	wndClass  = "HamRadioPanelWin32"
	wndTitle  = "HamRadio 服务端面板 2.0.0"
	winWidth  = 1020
	winHeight = 780

	tabID   = 2000
	timerID = 1
)

// 控件 id
const (
	idStart    = 1001
	idStop     = 1002
	idRestart  = 1003
	idBackup   = 1004
	idOpenDir  = 1005
	idRefresh  = 1006
	idSend     = 1007
	idPreset   = 1008
	idQuit     = 1009
	idPlRefresh = 1101
	idModToggle = 1201
	idModRefresh = 1202
	idModOpen    = 1203
	idBkNew     = 1301
	idBkRestore = 1302
	idBkDelete  = 1303
	idBkRefresh = 1304
	idBkOpen    = 1305
	idPropSave  = 1401
	idWxRefresh = 1501
	idWxListen  = 1502
	idWxOpen    = 1503
	idWxSaveTpl = 1504
	idListWx    = 1505
	idListPl    = 1102
	idListMods  = 1204
	idListBk    = 1306
	idMapCanvas = 1506
)

type ui struct {
	app  *App
	hwnd syscall.Handle
	font syscall.Handle
	tab  syscall.Handle
	pages [][]syscall.Handle

	hStatus   syscall.Handle
	hOnline   syscall.Handle
	hCmd      syscall.Handle
	hPreset   syscall.Handle
	hLog      syscall.Handle

	hPlayers    syscall.Handle
	hPlayerInfo syscall.Handle

	hMods    syscall.Handle
	hModInfo syscall.Handle

	hBackups syscall.Handle
	hBkInfo  syscall.Handle

	hPropKey [5]syscall.Handle
	hPropVal [5]syscall.Handle

	modItems []ModItem
	bkItems  []BackupItem

	// 地图页
	hWxList   syscall.Handle
	hWxInfo   syscall.Handle
	hWxStatus syscall.Handle
	hWxCmd    syscall.Handle
	hWxListen syscall.Handle
	hWxOpen   syscall.Handle

	wxDetected bool
	wxLoaded   bool
	wxErr      string
	wxPath     string
	wx         wxExport
	wxStations []wxStation
	wxSel      int
	wxImgBGRA  []byte
	wxPngSig   string
	wxImgW     int
	wxImgH     int
	hMap       syscall.Handle
	mapTick    int

	logSeq    int64
	logLines  int
	playerSig string
	modsDirty bool
	bkDirty   bool
	propsDone bool
	curTab    int
}

var gUI *ui

var propKeys = []string{"motd", "max-players", "online-mode", "difficulty", "pvp"}

func (u *ui) add(page int, h syscall.Handle) syscall.Handle {
	setFont(h, u.font)
	if page >= 0 {
		u.pages[page] = append(u.pages[page], h)
	}
	return h
}

func (u *ui) btn(page, id int, text string, x, y, w, h int) syscall.Handle {
	return u.add(page, child(u.hwnd, "BUTTON", text, wsTabStop|bsPushButton, x, y, w, h, id))
}

func (u *ui) label(page int, text string, x, y, w, h int) syscall.Handle {
	return u.add(page, child(u.hwnd, "STATIC", text, 0, x, y, w, h, 0))
}

func (u *ui) edit(page int, text string, x, y, w, h int, multi bool) syscall.Handle {
	st := uint32(wsTabStop | wsBorder | esLeft)
	if multi {
		st |= esMultiline | wsVScroll | esAutoVScroll
	}
	return u.add(page, child(u.hwnd, "EDIT", text, st, x, y, w, h, 0))
}

func (u *ui) roEdit(page int, text string, x, y, w, h int) syscall.Handle {
	return u.add(page, child(u.hwnd, "EDIT", text,
		wsTabStop|wsBorder|esLeft|esMultiline|wsVScroll|esAutoVScroll|esReadOnly, x, y, w, h, 0))
}

func (u *ui) list(page int, x, y, w, h int) syscall.Handle {
	return u.add(page, child(u.hwnd, "LISTBOX", "", wsTabStop|wsBorder|wsVScroll|lbsNotify|lbsNoIntegral, x, y, w, h, 0))
}

func (u *ui) combo(page, id int, x, y, w, h int) syscall.Handle {
	return u.add(page, child(u.hwnd, "COMBOBOX", "", wsTabStop|cbsDropDownList|wsVScroll, x, y, w, h, id))
}

func (u *ui) build() {
	u.font = guiFont()

	u.tab = u.add(-1, child(u.hwnd, "SysTabControl32", "", wsTabStop, 8, 8, winWidth-32, winHeight-72, tabID))
	p := make([]*uint16, 6)
	for i, s := range []string{"控制台", "玩家", "模组", "备份", "属性", "地图"} {
		p[i] = utf16(s)
	}
	// TCM_INSERTITEMW
	type tcitem struct {
		mask    uint32
		state   uint32
		stateID int32
		text    *uint16
		image   int32
		lParam  uintptr
	}
	for i := 0; i < 6; i++ {
		var it tcitem
		it.mask = 0x0001 // TCIF_TEXT
		it.text = p[i]
		pSendMessage.Call(uintptr(u.tab), 0x1300+0x000E /*TCM_INSERTITEMW*/, uintptr(i), uintptr(unsafe.Pointer(&it)))
	}
	u.pages = make([][]syscall.Handle, 6)

	// ---- 控制台 ----
	u.btn(0, idStart, "启动", 20, 60, 90, 30)
	u.btn(0, idStop, "停止", 118, 60, 90, 30)
	u.btn(0, idRestart, "重启", 216, 60, 90, 30)
	u.btn(0, idBackup, "立即备份", 314, 60, 110, 30)
	u.btn(0, idOpenDir, "打开目录", 432, 60, 110, 30)
	u.btn(0, idRefresh, "重新检测", 550, 60, 110, 30)
	u.btn(0, idQuit, "退出面板", 858, 60, 120, 30)

	u.hStatus = u.label(0, "状态：读取中…", 20, 100, 560, 78)
	u.hOnline = u.label(0, "在线：--", 596, 100, 380, 78)

	u.label(0, "命令", 20, 186, 60, 22)
	u.hCmd = u.edit(0, "", 60, 182, 700, 26, false)
	u.btn(0, idSend, "发送", 770, 182, 90, 26)
	u.hPreset = u.combo(0, idPreset, 868, 182, 140, 200)
	comboAdd(u.hPreset, "-- 常用指令 --")
	for _, s := range u.app.state.Presets {
		comboAdd(u.hPreset, s)
	}
	comboSet(u.hPreset, 0)

	u.hLog = u.roEdit(0, "", 20, 220, winWidth-72, winHeight-300)

	// ---- 玩家 ----
	u.hPlayers = u.list(1, 20, 60, 520, winHeight-140)
	u.btn(1, idPlRefresh, "刷新", 552, 60, 110, 30)
	u.label(1, "选中玩家看统计（挖掘 / 击杀 / 负重）", 552, 100, 420, 24)
	u.hPlayerInfo = u.roEdit(1, "", 552, 126, 420, winHeight-210)

	// ---- 模组 ----
	u.hMods = u.list(2, 20, 60, 620, winHeight-140)
	u.btn(2, idModToggle, "启用 / 禁用", 656, 60, 140, 30)
	u.btn(2, idModRefresh, "刷新", 806, 60, 90, 30)
	u.btn(2, idModOpen, "打开文件夹", 656, 100, 140, 30)
	u.hModInfo = u.roEdit(2, "", 656, 140, 316, winHeight-220)

	// ---- 备份 ----
	u.hBackups = u.list(3, 20, 60, 620, winHeight-140)
	u.btn(3, idBkNew, "新建备份", 656, 60, 140, 30)
	u.btn(3, idBkRestore, "恢复选中", 656, 100, 140, 30)
	u.btn(3, idBkDelete, "删除选中", 656, 140, 140, 30)
	u.btn(3, idBkRefresh, "刷新", 806, 60, 90, 30)
	u.btn(3, idBkOpen, "打开备份目录", 806, 100, 90, 30)
	u.hBkInfo = u.roEdit(3, "备份写入 panel-backups/，恢复前会先自动备份一次当前世界。", 656, 180, 316, winHeight-260)

	// ---- 属性 ----
	u.label(4, "常用 server.properties 键值（保存前会保留其余行）", 20, 60, 600, 24)
	for i, k := range propKeys {
		y := 96 + i*44
		u.hPropKey[i] = u.label(4, k, 20, y+4, 200, 24)
		u.hPropVal[i] = u.edit(4, "", 230, y, 560, 28, false)
	}
	u.btn(4, idPropSave, "保存", 810, 96, 90, 30)
	u.label(4, "改动在下次重启服务器后生效", 810, 136, 160, 24)

	// ---- 地图 ----
	u.hMap = u.add(5, child(u.hwnd, "STATIC", "", 0x0000000B /*SS_OWNERDRAW*/, mapX, mapY, mapW, mapH, idMapCanvas))
	u.hWxList = u.list(5, 656, 60, 320, 300)
	u.hWxInfo = u.roEdit(5, "读取中…", 656, 368, 320, 180)
	u.hWxStatus = u.label(5, "", 20, 570, 600, 30)
	u.label(5, "监听指令模板", 20, 540, 110, 24)
	tpl := u.app.state.ListenCommand
	if tpl == "" {
		tpl = "wxsat listen {station}"
	}
	u.hWxCmd = u.edit(5, tpl, 138, 536, 400, 26, false)
	u.btn(5, idWxSaveTpl, "保存模板", 546, 536, 90, 26)
	u.hWxListen = u.btn(5, idWxListen, "监听", 656, 556, 100, 30)
	u.btn(5, idWxRefresh, "刷新", 766, 556, 90, 30)
	u.hWxOpen = u.btn(5, idWxOpen, "打开导出目录", 866, 556, 110, 30)

	// 列表控件需要 id 才能收到 LBN_SELCHANGE
	setID(u.hPlayers, idListPl)
	setID(u.hMods, idListMods)
	setID(u.hBackups, idListBk)
	setID(u.hWxList, idListWx)

	u.showPage(0)
	u.refresh(true)
	u.pullLog()
}

func (u *ui) showPage(idx int) {
	for i, hs := range u.pages {
		v := uintptr(swHide)
		if i == idx {
			v = swShow
		}
		for _, h := range hs {
			pShowWindow.Call(uintptr(h), v)
		}
	}
	u.curTab = idx
	switch idx {
	case 1:
		u.refreshPlayers()
	case 2:
		u.refreshMods()
	case 3:
		u.refreshBackups()
	case 4:
		u.refreshProps()
	case 5:
		u.refreshMap()
	}
}

func (u *ui) refresh(force bool) {
	a := u.app
	st := a.status()
	a.mu.Lock()
	det := a.det
	auto := a.state.AutoRestart
	a.mu.Unlock()

	state := "未运行"
	if st.Running {
		state = "运行中"
	}
	if st.Starting {
		state = "启动中"
	}
	if st.Stopping {
		state = "停止中"
	}
	up := "--"
	if st.UptimeSec > 0 {
		up = (time.Duration(st.UptimeSec) * time.Second).String()
	}
	mem := "--"
	if st.MemKB > 0 {
		mem = fmt.Sprintf("%.0f MB", float64(st.MemKB)/1024)
	}
	line := fmt.Sprintf("状态：%s　PID %d　　运行 %s　　内存 %s\r\n自动重启：%v　　退出码 %d\r\n端口 %s　　脚本 %s\r\nJava %s（%s）",
		state, st.PID, up, mem, auto, st.ExitCode, det.Port, filepath.Base(det.Script), det.JavaVersion, det.Java)
	if det.Error != "" {
		line += "\r\n检测提示：" + det.Error
	}
	setText(u.hStatus, line)

	names := a.onlineNames()
	sig := strings.Join(names, ",")
	if len(names) == 0 {
		setText(u.hOnline, "在线：0 人")
	} else {
		setText(u.hOnline, fmt.Sprintf("在线：%d 人　%s", len(names), sig))
	}
	if sig != u.playerSig && u.curTab == 1 {
		u.playerSig = sig
		u.refreshPlayers()
		return
	}
	u.playerSig = sig

	enableButton(u, idStart, !st.Running && !st.Starting)
	enableButton(u, idStop, st.Running || st.Starting)
	_ = force
}

func enableButton(u *ui, id int, on bool) {
	h, _, _ := pGetDlgItem.Call(uintptr(u.hwnd), uintptr(id))
	if h != 0 {
		enable(syscall.Handle(h), on)
	}
}

func (u *ui) pullLog() {
	lines := u.app.log.since(u.logSeq)
	if len(lines) == 0 {
		return
	}
	var b strings.Builder
	for _, l := range lines {
		u.logSeq = l.Seq
		b.WriteString(l.Text)
		b.WriteString("\r\n")
	}
	u.logLines += len(lines)
	if u.logLines > 3000 {
		// 太长就只留最近 800 行，避免 EDIT 越滚越慢
		list := u.app.log.snapshot(800)
		pSetWindowText.Call(uintptr(u.hLog), uintptr(unsafe.Pointer(utf16(""))))
		var s strings.Builder
		for _, l := range list {
			s.WriteString(l.Text)
			s.WriteString("\r\n")
		}
		appendLine(u.hLog, s.String())
		u.logLines = len(list)
	} else {
		appendLine(u.hLog, b.String())
	}
	scrollBottom(u.hLog)
}

func (u *ui) refreshPlayers() {
	a := u.app
	listReset(u.hPlayers)
	for _, n := range a.onlineNames() {
		listAdd(u.hPlayers, n+"　（在线）")
	}
	// 只列当前在线的；离线玩家的历史统计仍可在「属性」里查 world/stats
	if len(a.onlineNames()) == 0 {
		listAdd(u.hPlayers, "（当前没有玩家在线）")
	}
}

func (u *ui) playerInfo() {
	i := listCur(u.hPlayers)
	if i < 0 {
		return
	}
	item := u.listItem(u.hPlayers, i)
	name := strings.TrimSpace(strings.Split(item, "　")[0])
	if name == "" {
		return
	}
	s := u.app.playerStats(name)
	var b strings.Builder
	b.WriteString("玩家：" + s.Name + "\r\n")
	b.WriteString(fmt.Sprintf("UUID：%s\r\n", s.UUID))
	if s.SessionSec > 0 {
		b.WriteString(fmt.Sprintf("本次在线：%s\r\n", (time.Duration(s.SessionSec) * time.Second).String()))
	}
	if !s.HasStats {
		b.WriteString("还没有统计数据（首次进服后生成）\r\n")
	} else {
		b.WriteString(fmt.Sprintf("总游戏时长：%s\r\n", (time.Duration(s.PlaySec) * time.Second).String()))
		b.WriteString(fmt.Sprintf("挖掘方块：%d\r\n", s.Mined))
		b.WriteString(fmt.Sprintf("放置方块：%d\r\n", s.Used))
		b.WriteString(fmt.Sprintf("击杀生物：%d\r\n", s.MobKills))
		b.WriteString(fmt.Sprintf("死亡次数：%d\r\n", s.Deaths))
		b.WriteString(fmt.Sprintf("行走距离：%.1f 格\r\n", float64(s.WalkCm)/100))
		b.WriteString(fmt.Sprintf("合成物品：%d\r\n", s.Crafted))
		b.WriteString(fmt.Sprintf("拾取物品：%d\r\n", s.PickedUp))
		for _, kv := range s.TopMined {
			b.WriteString(fmt.Sprintf("  常挖：%s ×%d\r\n", kv.Key, kv.Value))
		}
	}
	setText(u.hPlayerInfo, b.String())
}

func (u *ui) listItem(h syscall.Handle, i int) string {
	n, _, _ := pSendMessage.Call(uintptr(h), 0x0189 /*LB_GETTEXTLEN*/, uintptr(i), 0)
	if int32(n) < 0 {
		return ""
	}
	buf := make([]uint16, int(n)+4)
	pSendMessage.Call(uintptr(h), 0x018A /*LB_GETTEXT*/, uintptr(i), uintptr(unsafe.Pointer(&buf[0])))
	return syscall.UTF16ToString(buf)
}

func (u *ui) refreshMods() {
	listReset(u.hMods)
	items := u.app.modsList()
	u.modItems = items
	for _, m := range items {
		mark := "[开]"
		if !m.Enabled {
			mark = "[关]"
		}
		name := m.Name
		if name == "" {
			name = m.File
		}
		env := ""
		if m.Client {
			env = "　仅客户端"
		}
		listAdd(u.hMods, fmt.Sprintf("%s %s %s%s", mark, name, m.Version, env))
	}
	setText(u.hModInfo, fmt.Sprintf("共 %d 个文件。选中后点「启用 / 禁用」切换 .jar 与 .jar.disabled。", len(items)))
}

func (u *ui) modInfo() {
	i := listCur(u.hMods)
	if i < 0 || i >= len(u.modItems) {
		return
	}
	m := u.modItems[i]
	env := m.Env
	if env == "" {
		env = "both"
	}
	txt := fmt.Sprintf("文件：%s\r\n名称：%s\r\nID：%s\r\n版本：%s\r\n环境：%s\r\n大小：%.1f KB\r\n时间：%s\r\n状态：%v",
		m.File, m.Name, m.ID, m.Version, env, float64(m.Size)/1024, m.ModTime, m.Enabled)
	setText(u.hModInfo, txt)
}

func (u *ui) refreshBackups() {
	listReset(u.hBackups)
	items := u.app.listBackups()
	u.bkItems = items
	for _, b := range items {
		listAdd(u.hBackups, fmt.Sprintf("%s　%.1f MB　%s　%s", b.File, float64(b.Size)/1048576, b.Time, b.Label))
	}
	setText(u.hBkInfo, fmt.Sprintf("共 %d 个备份，目录 panel-backups/。恢复前会自动再备份一次当前世界。", len(items)))
}

func (u *ui) refreshProps() {
	v := u.app.propsView()
	for i, k := range propKeys {
		setText(u.hPropVal[i], v[k])
	}
	u.propsDone = true
}

func (u *ui) saveProps() {
	up := map[string]string{}
	for i, k := range propKeys {
		up[k] = strings.TrimSpace(getText(u.hPropVal[i]))
	}
	if err := u.app.propsSave(up); err != nil {
		msgBox(u.hwnd, "保存失败", err.Error(), mbIconError)
		return
	}
	u.app.log.add("[panel] server.properties 已保存：" + strings.Join(propKeys, ", "))
	msgBox(u.hwnd, "已保存", "server.properties 已更新，重启服务器后生效。", mbIconInfo)
}

// 事件入口：按钮点击与页签切换都落到这里。
func (u *ui) command(id int) {
	a := u.app
	switch id {
	case idStart:
		if err := a.start(); err != nil {
			msgBox(u.hwnd, "启动失败", err.Error(), mbIconError)
		}
	case idStop:
		if err := a.stop(); err != nil {
			msgBox(u.hwnd, "停止失败", err.Error(), mbIconError)
		}
	case idRestart:
		if err := a.restart(); err != nil {
			msgBox(u.hwnd, "重启失败", err.Error(), mbIconError)
		}
	case idBackup:
		go func() {
			if err := a.createBackup("手动"); err != nil {
				msgBox(u.hwnd, "备份失败", err.Error(), mbIconError)
			}
			u.bkDirty = true
		}()
	case idOpenDir:
		openPath(a.base)
	case idRefresh:
		det := a.redetect()
		if det.Error != "" {
			a.log.add("[panel] " + det.Error)
		} else {
			a.log.add(fmt.Sprintf("[panel] 重新检测：脚本 %s，jar %s，Java %s", det.Script, det.Jar, det.Java))
		}
		u.refresh(true)
	case idSend:
		cmd := getText(u.hCmd)
		out, err := a.exec(cmd, "panel")
		if err != nil {
			a.log.add("[panel] 命令失败：" + err.Error())
			return
		}
		if out != "" {
			a.log.add("[rcon] " + strings.ReplaceAll(strings.TrimSpace(out), "\n", "\r\n"))
		}
		setText(u.hCmd, "")
	case idPreset:
		i := comboCur(u.hPreset)
		if i > 0 && i-1 < len(a.state.Presets) {
			setText(u.hCmd, a.state.Presets[i-1])
		}
	case idQuit:
		if a.status().Running {
			if !ask(u.hwnd, "服务器还在运行", "服务器进程还在运行，退出面板会连带停止它。确定退出？") {
				return
			}
			a.kill()
		}
		pDestroyWindow.Call(uintptr(u.hwnd))
	case idPlRefresh:
		u.refreshPlayers()
	case idModToggle:
		i := listCur(u.hMods)
		if i < 0 || i >= len(u.modItems) {
			return
		}
		if err := a.modToggle(u.modItems[i].File); err != nil {
			msgBox(u.hwnd, "切换失败", err.Error(), mbIconError)
			return
		}
		u.refreshMods()
		u.modInfo()
	case idModRefresh:
		a.redetect()
		u.refreshMods()
	case idModOpen:
		openPath(filepath.Join(a.base, "mods"))
	case idBkNew:
		go func() {
			if err := a.createBackup("手动"); err != nil {
				msgBox(u.hwnd, "备份失败", err.Error(), mbIconError)
				return
			}
			u.bkDirty = true
		}()
	case idBkRestore:
		i := listCur(u.hBackups)
		if i < 0 || i >= len(u.bkItems) {
			return
		}
		b := u.bkItems[i]
		if !ask(u.hwnd, "恢复备份", "用 "+b.File+" 覆盖当前世界？覆盖前会先自动备份一次。") {
			return
		}
		go func() {
			if err := a.restoreBackup(b.File); err != nil {
				msgBox(u.hwnd, "恢复失败", err.Error(), mbIconError)
			}
			u.bkDirty = true
		}()
	case idBkDelete:
		i := listCur(u.hBackups)
		if i < 0 || i >= len(u.bkItems) {
			return
		}
		b := u.bkItems[i]
		if !ask(u.hwnd, "删除备份", "删除 "+b.File+"？此操作不可撤销。") {
			return
		}
		if err := a.deleteBackup(b.File); err != nil {
			msgBox(u.hwnd, "删除失败", err.Error(), mbIconError)
			return
		}
		u.refreshBackups()
	case idBkRefresh:
		u.refreshBackups()
	case idBkOpen:
		openPath(filepath.Join(a.base, "panel-backups"))
	case idPropSave:
		u.saveProps()
	case idWxRefresh:
		u.app.redetect()
		u.refreshMap()
	case idWxListen:
		u.listenStation()
	case idWxOpen:
		if u.wxPath != "" {
			openPath(filepath.Dir(u.wxPath))
		} else {
			openPath(filepath.Join(u.app.base, "config"))
		}
	case idWxSaveTpl:
		u.saveListenTemplate()
	}
}

// —— WndProc：所有窗口消息都从这里分发 ——

func wndProc(hwnd syscall.Handle, msg uint32, wParam, lParam uintptr) uintptr {
	u := gUI
	switch msg {
	case wmClose:
		if u != nil && u.app != nil && u.app.status().Running {
			if !ask(hwnd, "服务器还在运行", "服务器进程还在运行，关闭面板会连带停止它。确定关闭？") {
				return 0
			}
			u.app.kill()
		}
		pDestroyWindow.Call(uintptr(hwnd))
		return 0
	case wmDestroy:
		quit()
		return 0
	case wmCommand:
		if u == nil {
			break
		}
		id := int(uint16(wParam & 0xFFFF))
		code := int(uint16((wParam >> 16) & 0xFFFF))
		switch id {
		case idPreset:
			if code == 1 { // CBN_SELCHANGE
				u.command(idPreset)
			}
			return 0
		case idModToggle, idModRefresh, idModOpen, idBkNew, idBkRestore, idBkDelete, idBkRefresh, idBkOpen:
			if code == 0 {
				u.command(id)
			}
			return 0
		case idListPl:
			if code == 1 {
				u.playerInfo()
			}
			return 0
		case idListMods:
			if code == 1 {
				u.modInfo()
			}
			return 0
		case idListWx:
			if code == 1 {
				u.wxSel = listCur(u.hWxList)
				u.showWxStation()
				u.repaintMap()
			}
			return 0
		default:
			if code == 0 {
				u.command(id)
				return 0
			}
		}
	case wmNotify:
		if u != nil && lParam != 0 && notifyCode(lParam) == uint32(tcnSelChange) {
			// TCM_GETCURSEL
			r, _, _ := pSendMessage.Call(uintptr(u.tab), 0x1300+0x000B, 0, 0)
			u.showPage(int(int32(r)))
			return 0
		}
	case wmDrawItem:
		if u != nil && lParam != 0 {
			di := (*drawItemStruct)(unsafe.Pointer(lParam))
			if di.CtlID == idMapCanvas {
				u.paintMap(di.HDC)
				return 1
			}
		}
	case wmLButtonDown:
		if u != nil && u.curTab == pageMap {
			x := int(int16(lParam & 0xFFFF))
			y := int(int16((lParam >> 16) & 0xFFFF))
			u.mapClick(x, y)
		}
	case wmTimer:
		if u != nil {
			u.refresh(false)
			u.pullLog()
			if u.curTab == pageMap {
				u.mapTick++
				if u.mapTick%5 == 0 {
					u.refreshMap()
				}
			}
			if u.curTab == 1 && u.playerSig != "" {
				// 玩家列表跟着在线状态动
			}
		}
		return 0
	}
	r, _, _ := pDefWindowProc.Call(uintptr(hwnd), uintptr(msg), wParam, lParam)
	return r
}

// 供 main 调用的入口
func runUI(app *App) {
	initDPI()
	initCommonControls()
	u := &ui{app: app}
	gUI = u
	u.hwnd = newMainWindow(wndClass, wndTitle, winWidth, winHeight, 120, 80, syscall.NewCallback(wndProc))
	if u.hwnd == 0 {
		msgBox(0, "启动失败", "无法创建窗口。", mbIconError)
		os.Exit(1)
	}
	u.build()
	pSetTimer.Call(uintptr(u.hwnd), timerID, 1000, 0)
	show(u.hwnd)
	runLoop()
}
