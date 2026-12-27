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
	"archive/zip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// ---------- 玩家与统计 ----------

type KV struct {
	Key   string `json:"key"`
	Value int64  `json:"value"`
}

type PlayerStats struct {
	Name        string `json:"name"`
	UUID        string `json:"uuid"`
	Online      bool   `json:"online"`
	SessionSec  int64  `json:"sessionSec"`
	PlayTicks   int64  `json:"playTicks"`
	PlaySec     int64  `json:"playSec"`
	Mined       int64  `json:"mined"`
	Used        int64  `json:"used"`
	MobKills    int64  `json:"mobKills"`
	Deaths      int64  `json:"deaths"`
	WalkCm      int64  `json:"walkCm"`
	Crafted     int64  `json:"crafted"`
	PickedUp    int64  `json:"pickedUp"`
	Broken      int64  `json:"broken"`
	HasStats    bool   `json:"hasStats"`
	TopMined    []KV   `json:"topMined"`
	TopKilled   []KV   `json:"topKilled"`
}

type userEntry struct {
	Name string `json:"name"`
	UUID string `json:"uuid"`
}

func readUserCache(dir string) []userEntry {
	data, err := os.ReadFile(filepath.Join(dir, "usercache.json"))
	if err != nil {
		return nil
	}
	var out []userEntry
	if err := json.Unmarshal(data, &out); err == nil {
		return out
	}
	var one userEntry
	if err := json.Unmarshal(data, &one); err == nil && one.Name != "" {
		return []userEntry{one}
	}
	return nil
}

func uuidByName(dir, name string) string {
	for _, u := range readUserCache(dir) {
		if strings.EqualFold(u.Name, name) {
			return u.UUID
		}
	}
	return ""
}

func (a *App) onlineNames() []string {
	a.playerMu.Lock()
	defer a.playerMu.Unlock()
	out := make([]string, 0, len(a.players))
	for n := range a.players {
		out = append(out, n)
	}
	return out
}

func (a *App) playerStats(name string) PlayerStats {
	ps := PlayerStats{Name: name}
	levelName := a.det.LevelName
	if levelName == "" {
		levelName = "world"
	}
	uuid := uuidByName(a.base, name)
	ps.UUID = uuid

	a.playerMu.Lock()
	if t, ok := a.players[name]; ok {
		ps.Online = true
		ps.SessionSec = int64(time.Since(t).Seconds())
	}
	a.playerMu.Unlock()

	if uuid == "" {
		return ps
	}
	path := filepath.Join(a.base, levelName, "stats", uuid+".json")
	data, err := os.ReadFile(path)
	if err != nil {
		return ps
	}
	var raw struct {
		Stats map[string]map[string]int64 `json:"stats"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return ps
	}
	ps.HasStats = true
	custom := raw.Stats["minecraft:custom"]
	ps.PlayTicks = custom["minecraft:play_time"]
	ps.PlaySec = ps.PlayTicks / 20
	ps.MobKills = custom["minecraft:mob_kills"]
	ps.Deaths = custom["minecraft:deaths"]
	ps.WalkCm = custom["minecraft:walk_one_cm"]
	for _, v := range raw.Stats["minecraft:mined"] {
		ps.Mined += v
	}
	for _, v := range raw.Stats["minecraft:used"] {
		ps.Used += v
	}
	for _, v := range raw.Stats["minecraft:crafted"] {
		ps.Crafted += v
	}
	for _, v := range raw.Stats["minecraft:picked_up"] {
		ps.PickedUp += v
	}
	for _, v := range raw.Stats["minecraft:broken"] {
		ps.Broken += v
	}
	ps.TopMined = topN(raw.Stats["minecraft:mined"], 5)
	ps.TopKilled = topN(raw.Stats["minecraft:killed"], 5)
	return ps
}

func topN(m map[string]int64, n int) []KV {
	out := make([]KV, 0, len(m))
	for k, v := range m {
		out = append(out, KV{Key: strings.TrimPrefix(k, "minecraft:"), Value: v})
	}
	for i := 0; i < len(out); i++ {
		for j := i + 1; j < len(out); j++ {
			if out[j].Value > out[i].Value {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	if len(out) > n {
		out = out[:n]
	}
	return out
}

func readNameList(path string) []string {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var arr []userEntry
	if json.Unmarshal(data, &arr) == nil {
		var names []string
		for _, e := range arr {
			if e.Name != "" {
				names = append(names, e.Name)
			}
		}
		return names
	}
	var raw []map[string]any
	if json.Unmarshal(data, &raw) == nil {
		var names []string
		for _, e := range raw {
			if n, ok := e["name"].(string); ok && n != "" {
				names = append(names, n)
			}
		}
		return names
	}
	return nil
}

// ---------- Mod ----------

type ModItem struct {
	File    string `json:"file"`
	Size    int64  `json:"size"`
	ModTime string `json:"modTime"`
	ID      string `json:"id"`
	Name    string `json:"name"`
	Version string `json:"version"`
	Env     string `json:"env"`
	Enabled bool   `json:"enabled"`
	IsMod   bool   `json:"isMod"`
	Client  bool   `json:"client"`
}

func (a *App) modsList() []ModItem {
	dir := filepath.Join(a.base, "mods")
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	out := make([]ModItem, 0, len(ents))
	ids := map[string][]string{}
	for _, e := range ents {
		if e.IsDir() {
			continue
		}
		low := strings.ToLower(e.Name())
		enabled := strings.HasSuffix(low, ".jar")
		if !enabled && !strings.HasSuffix(low, ".jar.disabled") {
			continue
		}
		info, _ := e.Info()
		item := ModItem{File: e.Name(), Enabled: enabled}
		if info != nil {
			item.Size = info.Size()
			item.ModTime = info.ModTime().Format("2006-01-02 15:04")
		}
		full := filepath.Join(dir, e.Name())
		m := readModMeta(full)
		if m.OK {
			item.IsMod = true
			item.ID = m.ID
			item.Name = m.Name
			item.Version = m.Version
			item.Env = m.Environment
			item.Client = strings.EqualFold(m.Environment, "client")
			ids[m.ID] = append(ids[m.ID], e.Name())
		}
		out = append(out, item)
	}
	// 同一 modid 出现两个，标记出来（界面上靠文件名重复判断）
	for i := range out {
		if out[i].ID != "" && len(ids[out[i].ID]) > 1 {
			out[i].Name = out[i].Name + "（同 ID 重复）"
		}
	}
	return out
}

func (a *App) modToggle(file string) error {
	full := filepath.Join(a.base, "mods", file)
	if !strings.HasPrefix(filepath.Clean(full), filepath.Clean(filepath.Join(a.base, "mods"))) {
		return errors.New("非法文件名")
	}
	low := strings.ToLower(file)
	switch {
	case strings.HasSuffix(low, ".jar.disabled"):
		return os.Rename(full, strings.TrimSuffix(full, ".disabled"))
	case strings.HasSuffix(low, ".jar"):
		return os.Rename(full, full+".disabled")
	}
	return errors.New("不是 jar 文件")
}

// ---------- 备份 ----------

type BackupItem struct {
	File  string `json:"file"`
	Label string `json:"label"`
	Size  int64  `json:"size"`
	Time  string `json:"time"`
}

func (a *App) backupDir() string {
	d := filepath.Join(a.base, "panel-backups")
	os.MkdirAll(d, 0755)
	return d
}

func (a *App) listBackups() []BackupItem {
	dir := a.backupDir()
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	out := make([]BackupItem, 0, len(ents))
	for _, e := range ents {
		if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".zip") {
			continue
		}
		info, _ := e.Info()
		it := BackupItem{File: e.Name()}
		if info != nil {
			it.Size = info.Size()
			it.Time = info.ModTime().Format("2006-01-02 15:04")
		}
		base := strings.TrimSuffix(e.Name(), ".zip")
		parts := strings.SplitN(base, "__", 2)
		if len(parts) == 2 {
			it.Label = parts[1]
		}
		out = append(out, it)
	}
	for i := 0; i < len(out); i++ {
		for j := i + 1; j < len(out); j++ {
			if out[j].Time > out[i].Time {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out
}

func sanitizeLabel(s string) string {
	if s == "" {
		return "手动"
	}
	r := strings.NewReplacer("/", "-", "\\", "-", ":", "-", "*", "-", "?", "-", "\"", "-", "<", "-", ">", "-", "|", "-")
	s = r.Replace(s)
	if len([]rune(s)) > 40 {
		s = string([]rune(s)[:40])
	}
	return s
}

func (a *App) createBackup(label string) error {
	a.backupMu.Lock()
	if a.backupBusy {
		a.backupMu.Unlock()
		return errors.New("已经有一份备份在进行")
	}
	a.backupBusy = true
	a.backupMsg = "准备中"
	a.backupMu.Unlock()

	go func() {
		defer func() {
			a.backupMu.Lock()
			a.backupBusy = false
			a.backupMsg = ""
			a.backupMu.Unlock()
		}()
		label = sanitizeLabel(label)
		st := a.status()
		saveOff := false
		defer func() {
			if saveOff {
				a.exec("save-on", "panel")
			}
		}()
		if st.Running {
			saveOff = true
			a.backupMu.Lock()
			a.backupMsg = "暂停写盘"
			a.backupMu.Unlock()
			a.exec("save-off", "panel")
			var seq0 int64
			if last := a.log.snapshot(1); len(last) == 1 {
				seq0 = last[0].Seq
			}
			a.exec("save-all flush", "panel")
			// 等这一条 flush 之后的保存完成提示，不能拿旧提示充数
			deadline := time.Now().Add(15 * time.Second)
			ok := false
			for time.Now().Before(deadline) {
				for _, l := range a.log.since(seq0) {
					if strings.Contains(l.Text, "Saved the game") {
						ok = true
						break
					}
				}
				if ok {
					break
				}
				time.Sleep(400 * time.Millisecond)
			}
			if !ok {
				time.Sleep(2 * time.Second)
			}
		}
		a.backupMu.Lock()
		a.backupMsg = "打包中"
		a.backupMu.Unlock()
		name := time.Now().Format("20060102-150405") + "__" + label + ".zip"
		target := filepath.Join(a.backupDir(), name)
		err := a.zipWorld(target)
		if err != nil {
			a.log.add("[panel] 备份失败：" + err.Error())
			return
		}
		a.log.add("[panel] 备份完成：" + name)
		a.applyRetention()
	}()
	return nil
}

func (a *App) zipWorld(target string) error {
	tmp := target + ".part"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	zw := zip.NewWriter(f)
	levelName := a.det.LevelName
	if levelName == "" {
		levelName = "world"
	}
	roots := []string{levelName, "config"}
	var total int64
	for _, root := range roots {
		full := filepath.Join(a.base, root)
		if _, err := os.Stat(full); err != nil {
			continue
		}
		err := filepath.Walk(full, func(p string, info os.FileInfo, err error) error {
			if err != nil || info == nil || info.IsDir() {
				return nil
			}
			if strings.HasSuffix(info.Name(), ".lock") {
				return nil
			}
			rel, err := filepath.Rel(a.base, p)
			if err != nil {
				return nil
			}
			rel = filepath.ToSlash(rel)
			w, err := zw.Create(rel)
			if err != nil {
				return err
			}
			src, err := os.Open(p)
			if err != nil {
				return nil
			}
			defer src.Close()
			n, _ := io.Copy(w, src)
			total += n
			if total%20000000 < n {
				a.backupMu.Lock()
				a.backupMsg = fmt.Sprintf("打包中 %.0f MB", float64(total)/1048576)
				a.backupMu.Unlock()
			}
			return nil
		})
		if err != nil {
			zw.Close()
			f.Close()
			os.Remove(tmp)
			return err
		}
	}
	if err := zw.Close(); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	f.Close()
	return os.Rename(tmp, target)
}

func (a *App) applyRetention() {
	keep := a.state.BackupKeep
	if keep <= 0 {
		return
	}
	list := a.listBackups()
	if len(list) <= keep {
		return
	}
	for _, it := range list[keep:] {
		os.Remove(filepath.Join(a.backupDir(), it.File))
	}
}

func (a *App) deleteBackup(file string) error {
	if strings.Contains(file, "..") || strings.ContainsAny(file, `/\`) {
		return errors.New("非法文件名")
	}
	return os.Remove(filepath.Join(a.backupDir(), file))
}

func (a *App) restoreBackup(file string) error {
	if strings.Contains(file, "..") || strings.ContainsAny(file, `/\`) {
		return errors.New("非法文件名")
	}
	src := filepath.Join(a.backupDir(), file)
	if _, err := os.Stat(src); err != nil {
		return errors.New("备份文件不存在")
	}
	wasRunning := a.status().Running
	if wasRunning {
		a.stop()
		for i := 0; i < 60; i++ {
			time.Sleep(time.Second)
			if !a.status().Running {
				break
			}
		}
	}
	// 先给当前存档留一份，还原是单向操作
	a.createBackup("还原前自动")
	time.Sleep(300 * time.Millisecond)
	for i := 0; i < 300; i++ {
		a.backupMu.Lock()
		busy := a.backupBusy
		a.backupMu.Unlock()
		if !busy {
			break
		}
		time.Sleep(time.Second)
	}

	zr, err := zip.OpenReader(src)
	if err != nil {
		return err
	}
	defer zr.Close()
	for _, f := range zr.File {
		name := filepath.ToSlash(f.Name)
		if strings.Contains(name, "..") || strings.HasPrefix(name, "/") {
			continue
		}
		dst := filepath.Join(a.base, filepath.FromSlash(name))
		if f.FileInfo().IsDir() {
			os.MkdirAll(dst, 0755)
			continue
		}
		os.MkdirAll(filepath.Dir(dst), 0755)
		rc, err := f.Open()
		if err != nil {
			continue
		}
		out, err := os.Create(dst)
		if err != nil {
			rc.Close()
			continue
		}
		io.Copy(out, rc)
		out.Close()
		rc.Close()
	}
	a.log.add("[panel] 已从 " + file + " 还原")
	if wasRunning {
		return a.start()
	}
	return nil
}

// ---------- server.properties ----------

var commonPropKeys = []string{
	"motd", "server-port", "max-players", "online-mode", "white-list", "enforce-whitelist",
	"difficulty", "gamemode", "pvp", "spawn-protection", "view-distance", "simulation-distance", "level-name",
}

func (a *App) propsView() map[string]string {
	props, _ := readProps(a.base)
	out := map[string]string{}
	for _, k := range commonPropKeys {
		out[k] = props[k]
	}
	return out
}

func (a *App) propsSave(updates map[string]string) error {
	clean := map[string]string{}
	for k, v := range updates {
		k = strings.TrimSpace(k)
		if k == "" || strings.ContainsAny(k, " \t\n=") {
			continue
		}
		clean[k] = strings.TrimSpace(v)
	}
	if len(clean) == 0 {
		return errors.New("没有要保存的键")
	}
	if err := writeProps(a.base, clean); err != nil {
		return err
	}
	a.redetect()
	return nil
}

func itoa(n int) string { return strconv.Itoa(n) }
