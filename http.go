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

import (
	"embed"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

//go:embed web/index.html
var webFS embed.FS

type handler struct {
	app *App
}

func (h *handler) json(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	json.NewEncoder(w).Encode(v)
}

func (h *handler) fail(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": msg})
}

func (h *handler) ok(w http.ResponseWriter, extra map[string]any) {
	if extra == nil {
		extra = map[string]any{}
	}
	extra["ok"] = true
	h.json(w, extra)
}

func (h *handler) auth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		h.app.mu.Lock()
		pass := h.app.state.Password
		h.app.mu.Unlock()
		if pass != "" {
			got := r.Header.Get("X-Panel-Pass")
			if got == "" {
				got = r.URL.Query().Get("pass")
			}
			if got != pass {
				h.fail(w, 401, "需要面板密码")
				return
			}
		}
		next(w, r)
	}
}

func (h *handler) routes() http.Handler {
	mux := http.NewServeMux()
	a := h.app

	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		data, _ := webFS.ReadFile("web/index.html")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(data)
	})

	mux.HandleFunc("/api/ping", func(w http.ResponseWriter, r *http.Request) {
		a.mu.Lock()
		need := a.state.Password != ""
		a.mu.Unlock()
		h.json(w, map[string]any{"ok": true, "needPass": need, "app": "HamRadioPanel", "ver": panelVer})
	})

	mux.HandleFunc("/api/status", h.auth(func(w http.ResponseWriter, r *http.Request) {
		a.mu.Lock()
		det := a.det
		st := a.state
		a.mu.Unlock()
		a.backupMu.Lock()
		b := map[string]any{"busy": a.backupBusy, "msg": a.backupMsg}
		a.backupMu.Unlock()
		h.json(w, map[string]any{
			"ok":       true,
			"proc":     a.status(),
			"det":      det,
			"online":   a.onlineNames(),
			"backup":   b,
			"state":    map[string]any{"startScript": st.StartScript, "jar": st.Jar, "backupKeep": st.BackupKeep, "autoRestart": st.AutoRestart, "presets": st.Presets, "needPass": st.Password != ""},
			"now":      time.Now().Format("2006-01-02 15:04:05"),
		})
	}))

	mux.HandleFunc("/api/logs", h.auth(func(w http.ResponseWriter, r *http.Request) {
		var seq int64
		fmt.Sscanf(r.URL.Query().Get("seq"), "%d", &seq)
		h.json(w, map[string]any{"ok": true, "lines": a.log.since(seq)})
	}))

	mux.HandleFunc("/api/logs/stream", h.auth(func(w http.ResponseWriter, r *http.Request) {
		fl, ok := w.(http.Flusher)
		if !ok {
			h.fail(w, 500, "不支持流式输出")
			return
		}
		w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")
		ch := a.log.subscribe()
		defer a.log.unsubscribe(ch)
		for _, l := range a.log.snapshot(400) {
			b, _ := json.Marshal(l)
			fmt.Fprintf(w, "data: %s\n\n", b)
		}
		fl.Flush()
		hb := time.NewTicker(20 * time.Second)
		defer hb.Stop()
		for {
			select {
			case <-r.Context().Done():
				return
			case <-hb.C:
				fmt.Fprint(w, ": ping\n\n")
				fl.Flush()
			case l, open := <-ch:
				if !open {
					return
				}
				b, _ := json.Marshal(l)
				fmt.Fprintf(w, "data: %s\n\n", b)
				fl.Flush()
			}
		}
	}))

	mux.HandleFunc("/api/start", h.auth(func(w http.ResponseWriter, r *http.Request) {
		if err := a.start(); err != nil {
			h.fail(w, 400, err.Error())
			return
		}
		h.ok(w, nil)
	}))
	mux.HandleFunc("/api/stop", h.auth(func(w http.ResponseWriter, r *http.Request) {
		if err := a.stop(); err != nil {
			h.fail(w, 400, err.Error())
			return
		}
		h.ok(w, nil)
	}))
	mux.HandleFunc("/api/kill", h.auth(func(w http.ResponseWriter, r *http.Request) {
		a.kill()
		a.log.add("[panel] 已强制结束进程")
		h.ok(w, nil)
	}))
	mux.HandleFunc("/api/restart", h.auth(func(w http.ResponseWriter, r *http.Request) {
		if err := a.restart(); err != nil {
			h.fail(w, 400, err.Error())
			return
		}
		h.ok(w, nil)
	}))

	mux.HandleFunc("/api/command", h.auth(func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Cmd string `json:"cmd"` }
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			h.fail(w, 400, "请求格式不对")
			return
		}
		out, err := a.exec(body.Cmd, "面板")
		if err != nil {
			h.fail(w, 400, err.Error())
			return
		}
		h.ok(w, map[string]any{"out": out})
	}))

	mux.HandleFunc("/api/players", h.auth(func(w http.ResponseWriter, r *http.Request) {
		seen := map[string]bool{}
		var all []string
		for _, n := range readNameList(filepath.Join(a.base, "whitelist.json")) {
			if !seen[n] {
				seen[n] = true
				all = append(all, n)
			}
		}
		for _, n := range readNameList(filepath.Join(a.base, "ops.json")) {
			if !seen[n] {
				seen[n] = true
				all = append(all, n)
			}
		}
		for _, u := range readUserCache(a.base) {
			if u.Name != "" && !seen[u.Name] {
				seen[u.Name] = true
				all = append(all, u.Name)
			}
		}
		online := a.onlineNames()
		for _, n := range online {
			if !seen[n] {
				seen[n] = true
				all = append(all, n)
			}
		}
		bans := readNameList(filepath.Join(a.base, "banned-players.json"))
		h.json(w, map[string]any{"ok": true, "online": online, "all": all, "banned": bans})
	}))

	mux.HandleFunc("/api/players/detail", h.auth(func(w http.ResponseWriter, r *http.Request) {
		name := r.URL.Query().Get("name")
		if name == "" {
			h.fail(w, 400, "缺少玩家名")
			return
		}
		h.json(w, map[string]any{"ok": true, "stats": a.playerStats(name)})
	}))

	mux.HandleFunc("/api/players/op", h.auth(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Name string `json:"name"`
			Op   bool   `json:"op"`
		}
		json.NewDecoder(r.Body).Decode(&body)
		cmd := "deop " + body.Name
		if body.Op {
			cmd = "op " + body.Name
		}
		out, err := a.exec(cmd, "面板")
		if err != nil {
			h.fail(w, 400, err.Error())
			return
		}
		h.ok(w, map[string]any{"out": out})
	}))

	mux.HandleFunc("/api/mods", h.auth(func(w http.ResponseWriter, r *http.Request) {
		h.json(w, map[string]any{"ok": true, "mods": a.modsList()})
	}))
	mux.HandleFunc("/api/mods/toggle", h.auth(func(w http.ResponseWriter, r *http.Request) {
		var body struct{ File string `json:"file"` }
		json.NewDecoder(r.Body).Decode(&body)
		if err := a.modToggle(body.File); err != nil {
			h.fail(w, 400, err.Error())
			return
		}
		a.log.add("[panel] 切换 Mod 启用状态：" + body.File)
		h.ok(w, nil)
	}))
	mux.HandleFunc("/api/mods/delete", h.auth(func(w http.ResponseWriter, r *http.Request) {
		file := r.URL.Query().Get("file")
		if strings.Contains(file, "..") || strings.ContainsAny(file, `/\`) {
			h.fail(w, 400, "非法文件名")
			return
		}
		if err := os.Remove(filepath.Join(a.base, "mods", file)); err != nil {
			h.fail(w, 400, err.Error())
			return
		}
		a.log.add("[panel] 已删除 Mod：" + file)
		h.ok(w, nil)
	}))
	mux.HandleFunc("/api/mods/upload", h.auth(func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 200<<20)
		if err := r.ParseMultipartForm(200 << 20); err != nil {
			h.fail(w, 400, "上传失败："+err.Error())
			return
		}
		file, fh, err := r.FormFile("file")
		if err != nil {
			h.fail(w, 400, "没有收到文件")
			return
		}
		defer file.Close()
		name := filepath.Base(fh.Filename)
		if !strings.HasSuffix(strings.ToLower(name), ".jar") {
			h.fail(w, 400, "只接受 .jar")
			return
		}
		dst := filepath.Join(a.base, "mods", name)
		out, err := os.Create(dst)
		if err != nil {
			h.fail(w, 500, err.Error())
			return
		}
		io.Copy(out, file)
		out.Close()
		a.log.add("[panel] 上传 Mod：" + name)
		h.ok(w, map[string]any{"file": name})
	}))

	mux.HandleFunc("/api/props", h.auth(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			var body map[string]string
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				h.fail(w, 400, "请求格式不对")
				return
			}
			if err := a.propsSave(body); err != nil {
				h.fail(w, 400, err.Error())
				return
			}
			a.log.add("[panel] 已更新 server.properties")
			h.ok(w, map[string]any{"props": a.propsView()})
			return
		}
		raw, _ := os.ReadFile(filepath.Join(a.base, "server.properties"))
		h.json(w, map[string]any{"ok": true, "props": a.propsView(), "raw": string(raw)})
	}))

	mux.HandleFunc("/api/backups", h.auth(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case "POST":
			var body struct{ Label string `json:"label"` }
			json.NewDecoder(r.Body).Decode(&body)
			if err := a.createBackup(body.Label); err != nil {
				h.fail(w, 400, err.Error())
				return
			}
			h.ok(w, nil)
		case "DELETE":
			if err := a.deleteBackup(r.URL.Query().Get("file")); err != nil {
				h.fail(w, 400, err.Error())
				return
			}
			h.ok(w, nil)
		default:
			h.json(w, map[string]any{"ok": true, "list": a.listBackups()})
		}
	}))
	mux.HandleFunc("/api/backups/restore", h.auth(func(w http.ResponseWriter, r *http.Request) {
		var body struct{ File string `json:"file"` }
		json.NewDecoder(r.Body).Decode(&body)
		go func() {
			if err := a.restoreBackup(body.File); err != nil {
				a.log.add("[panel] 还原失败：" + err.Error())
			}
		}()
		h.ok(w, map[string]any{"msg": "已在后台开始还原，看控制台输出"})
	}))
	mux.HandleFunc("/api/backups/download", h.auth(func(w http.ResponseWriter, r *http.Request) {
		file := r.URL.Query().Get("file")
		if strings.Contains(file, "..") || strings.ContainsAny(file, `/\`) {
			http.NotFound(w, r)
			return
		}
		http.ServeFile(w, r, filepath.Join(a.backupDir(), file))
	}))

	mux.HandleFunc("/api/tasks", h.auth(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case "POST":
			var t Task
			if err := json.NewDecoder(r.Body).Decode(&t); err != nil {
				h.fail(w, 400, "请求格式不对")
				return
			}
			saved, err := a.saveTask(t)
			if err != nil {
				h.fail(w, 400, err.Error())
				return
			}
			h.ok(w, map[string]any{"task": saved})
		case "DELETE":
			var id int64
			fmt.Sscanf(r.URL.Query().Get("id"), "%d", &id)
			a.deleteTask(id)
			h.ok(w, nil)
		default:
			h.json(w, map[string]any{"ok": true, "list": a.tasksView()})
		}
	}))

	mux.HandleFunc("/api/config", h.auth(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			var body struct {
				StartScript string   `json:"startScript"`
				Jar         string   `json:"jar"`
				BackupKeep  int      `json:"backupKeep"`
				Presets     []string `json:"presets"`
				AutoRestart bool     `json:"autoRestart"`
				Password    string   `json:"password"`
			}
			json.NewDecoder(r.Body).Decode(&body)
			a.mu.Lock()
			a.state.StartScript = body.StartScript
			a.state.Jar = body.Jar
			if body.BackupKeep > 0 {
				a.state.BackupKeep = body.BackupKeep
			}
			if body.Presets != nil {
				a.state.Presets = body.Presets
			}
			a.state.AutoRestart = body.AutoRestart
			a.state.Password = body.Password
			a.mu.Unlock()
			a.saveState()
			h.ok(w, nil)
			return
		}
		a.mu.Lock()
		det := a.det
		st := a.state
		a.mu.Unlock()
		h.json(w, map[string]any{"ok": true, "det": det, "state": st, "base": a.base})
	}))

	mux.HandleFunc("/api/exit", h.auth(func(w http.ResponseWriter, r *http.Request) {
		h.ok(w, nil)
		a.log.add("[panel] 面板退出（服务端进程不随之停止）")
		go func() {
			time.Sleep(400 * time.Millisecond)
			os.Exit(0)
		}()
	}))

	mux.HandleFunc("/api/redetect", h.auth(func(w http.ResponseWriter, r *http.Request) {
		d := a.redetect()
		h.json(w, map[string]any{"ok": true, "det": d})
	}))

	mux.HandleFunc("/api/selfcheck", h.auth(func(w http.ResponseWriter, r *http.Request) {
		h.json(w, map[string]any{"ok": true, "items": a.selfCheck()})
	}))

	return mux
}

// selfCheck 把能验证的项目挨个跑一遍，给自检页用。
func (a *App) selfCheck() []map[string]any {
	out := []map[string]any{}
	a.mu.Lock()
	det := a.det
	st := a.state
	a.mu.Unlock()

	add := func(name, level, msg string) {
		out = append(out, map[string]any{"name": name, "level": level, "msg": msg})
	}

	// Java
	if det.Java == "" {
		add("Java", "bad", "没找到 Java")
	} else if det.JavaLow {
		add("Java", "warn", det.Java+" 主版本 " + itoa(det.JavaMajor) + "，26.2 需要 25")
	} else {
		add("Java", "ok", det.Java+"（版本 " + itoa(det.JavaMajor) + "）")
	}

	// 启动脚本
	if st.StartScript != "" {
		add("启动方式", "ok", "使用脚本 "+st.StartScript)
	} else if det.Script != "" {
		add("启动方式", "ok", "使用目录里的 "+det.Script)
	} else if det.Jar != "" {
		add("启动方式", "warn", "没有脚本，将用 java -jar "+det.Jar+" nogui")
	} else {
		add("启动方式", "bad", "既没有 .bat 也没有服务端 jar")
	}

	// server.properties
	props, _ := readProps(a.base)
	if len(props) == 0 {
		add("server.properties", "bad", "读不到，可能路径不对")
	} else {
		level := "ok"
		msg := "端口 " + props["server-port"] + "，最大人数 " + props["max-players"] + "，level-name " + props["level-name"]
		if props["online-mode"] == "true" {
			msg += "；online-mode=true 说明没走 LittleSkin 验证"
		}
		add("server.properties", level, msg)
		if props["enable-rcon"] != "true" {
			add("RCON", "warn", "未开启，命令走控制台输入，回显看不到")
		} else {
			add("RCON", "ok", "已开启，端口 "+props["rcon.port"])
		}
	}

	// 存档目录
	levelName := det.LevelName
	if levelName == "" {
		levelName = props["level-name"]
	}
	if levelName == "" {
		levelName = "world"
	}
	if _, err := os.Stat(filepath.Join(a.base, levelName, "level.dat")); err != nil {
		add("存档", "bad", "找不到 "+levelName+"/level.dat")
	} else {
		add("存档", "ok", levelName)
	}

	// Mod
	mods := a.modsList()
	client := 0
	for _, m := range mods {
		if m.Client && m.Enabled {
			client++
		}
	}
	add("Mod", "ok", itoa(len(mods))+" 个 jar，其中 client-only "+itoa(client)+" 个")
	if det.ModVersion != "" {
		lv := "ok"
		msg := "hamradio " + det.ModVersion
		if det.ModVersion != panelTargetMod {
			lv = "warn"
			msg += "（面板按 " + panelTargetMod + " 校验）"
		}
		add("hamradio", lv, msg)
	} else {
		add("hamradio", "warn", "mods 里没找到 hamradio")
	}

	// 端口占用
	if det.PortBusy {
		add("端口", "warn", itoa(det.ServerPort)+" 已被占用，服务端可能还没退干净")
	} else {
		add("端口", "ok", itoa(det.ServerPort)+" 空闲")
	}

	// 磁盘
	if free, total := diskFreeTotal(a.base); total > 0 {
		pct := 0.0
		if total > 0 {
			pct = float64(free) / float64(total) * 100
		}
		lv := "ok"
		if pct < 10 {
			lv = "warn"
		}
		add("磁盘", lv, fmt.Sprintf("剩余 %.1f GB / %.1f GB", float64(free)/1073741824, float64(total)/1073741824))
	}

	// 面板端口
	add("面板", "ok", "http://127.0.0.1:"+itoa(panelPort))
	return out
}
