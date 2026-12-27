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
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Task 是一条定时任务。
type Task struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	Kind    string `json:"kind"`    // backup | restart | command | broadcast | stop
	Mode    string `json:"mode"`    // daily | every | interval
	At      string `json:"at"`      // daily 用，HH:MM
	Every   int    `json:"every"`   // every 用小时数
	Minutes int    `json:"minutes"` // interval 用分钟数
	Text    string `json:"text"`    // command/broadcast 用
	Keep    int    `json:"keep"`    // backup 用保留份数
	Enabled bool   `json:"enabled"`
	LastRun string `json:"lastRun"`
	LastRet string `json:"lastResult"`
	nextRun time.Time
}

// PanelState 只存状态，不存配置，删掉不影响使用。
type PanelState struct {
	StartScript string   `json:"startScript"`
	Jar         string   `json:"jar"`
	PanelPort   int      `json:"panelPort"`
	BackupKeep  int      `json:"backupKeep"`
	Presets     []string `json:"presets"`
	Tasks       []Task   `json:"tasks"`
	AutoRestart bool     `json:"autoRestart"`
	Password    string   `json:"password"`
	LastTab     string   `json:"lastTab"`
	// ListenCommand 是「地图」页点「监听」时发给气象卫星附属的指令模板，
	// 可用占位符 {station}（站点 ID）与 {name}（站点名）。
	ListenCommand string `json:"listenCommand"`
}

// LogLine 是控制台的一行。
type LogLine struct {
	Seq  int64  `json:"seq"`
	Text string `json:"text"`
}

// LogBuf 是固定容量的控制台环形缓冲。
type LogBuf struct {
	mu    sync.Mutex
	lines []LogLine
	max   int
	seq   int64
	subs  map[chan LogLine]struct{}
}

func newLogBuf(max int) *LogBuf {
	return &LogBuf{max: max, subs: map[chan LogLine]struct{}{}}
}

func (b *LogBuf) add(text string) {
	b.mu.Lock()
	b.seq++
	l := LogLine{Seq: b.seq, Text: text}
	b.lines = append(b.lines, l)
	if len(b.lines) > b.max {
		b.lines = b.lines[len(b.lines)-b.max:]
	}
	subs := make([]chan LogLine, 0, len(b.subs))
	for c := range b.subs {
		subs = append(subs, c)
	}
	b.mu.Unlock()
	for _, c := range subs {
		select {
		case c <- l:
		default:
		}
	}
}

func (b *LogBuf) since(seq int64) []LogLine {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]LogLine, 0, 64)
	for _, l := range b.lines {
		if l.Seq > seq {
			out = append(out, l)
		}
	}
	return out
}

func (b *LogBuf) snapshot(n int) []LogLine {
	b.mu.Lock()
	defer b.mu.Unlock()
	if n <= 0 || n > len(b.lines) {
		n = len(b.lines)
	}
	out := make([]LogLine, n)
	copy(out, b.lines[len(b.lines)-n:])
	return out
}

func (b *LogBuf) subscribe() chan LogLine {
	c := make(chan LogLine, 512)
	b.mu.Lock()
	b.subs[c] = struct{}{}
	b.mu.Unlock()
	return c
}

func (b *LogBuf) unsubscribe(c chan LogLine) {
	b.mu.Lock()
	delete(b.subs, c)
	b.mu.Unlock()
	close(c)
}

func (b *LogBuf) clear() {
	b.mu.Lock()
	b.lines = nil
	b.mu.Unlock()
}

// App 是整个面板的运行时。
type App struct {
	base string
	log  *LogBuf

	mu      sync.Mutex
	det     Detect
	state   PanelState
	proc    *exec.Cmd
	stdin   io.WriteCloser
	pid     int
	running bool
	starting bool
	stopping bool
	startedAt time.Time
	exitCode  int
	lastExit  time.Time
	crashCount int
	crashWindow time.Time
	restartQueued bool

	players   map[string]time.Time // 名字 -> 登录时间
	playerMu  sync.Mutex

	backupMu  sync.Mutex
	backupBusy bool
	backupMsg  string

	rconMu sync.Mutex
	rcon   *RconClient

	startMu sync.Mutex
}

var (
	reJoined = regexp.MustCompile(`\]?:?\s*([A-Za-z0-9_]{1,16})\s+joined the game`)
	reLeft   = regexp.MustCompile(`\]?:?\s*([A-Za-z0-9_]{1,16})\s+left the game`)
	reDone   = regexp.MustCompile(`Done \([0-9.]+s\)!`)
	reList   = regexp.MustCompile(`There are (\d+) of a max of (\d+) players online:?\s*(.*)`)
)

func statePath(base string) string { return filepath.Join(base, "panel-state.json") }
func auditPath(base string) string { return filepath.Join(base, "panel-audit.log") }

func defaultState() PanelState {
	return PanelState{
		PanelPort:   8620,
		BackupKeep:  7,
		AutoRestart: true,
		Presets:     []string{"time set day", "weather clear", "save-all flush", "list"},
		ListenCommand: "wxsat listen {station}",
	}
}

func loadState(base string) PanelState {
	st := defaultState()
	data, err := os.ReadFile(statePath(base))
	if err != nil {
		return st
	}
	if err := json.Unmarshal(data, &st); err != nil {
		return defaultState()
	}
	if st.PanelPort == 0 {
		st.PanelPort = 8620
	}
	if st.BackupKeep <= 0 {
		st.BackupKeep = 7
	}
	if st.Presets == nil {
		st.Presets = defaultState().Presets
	}
	return st
}

func (a *App) saveState() {
	a.mu.Lock()
	data, err := json.MarshalIndent(a.state, "", "  ")
	a.mu.Unlock()
	if err != nil {
		return
	}
	os.WriteFile(statePath(a.base), data, 0644)
}

func (a *App) audit(source, cmd string) {
	f, err := os.OpenFile(auditPath(a.base), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "%s\t%s\t%s\n", time.Now().Format("2006-01-02 15:04:05"), source, cmd)
}

// redetect 重新扫一遍目录，并同步 rcon 配置。
func (a *App) redetect() Detect {
	d := scanServer(a.base)
	a.mu.Lock()
	a.det = d
	st := a.state
	a.mu.Unlock()
	if st.StartScript != "" {
		found := false
		for _, s := range d.Scripts {
			if s == st.StartScript {
				found = true
			}
		}
		if !found {
			a.mu.Lock()
			a.state.StartScript = ""
			a.mu.Unlock()
			a.saveState()
		}
	}
	if st.Jar != "" {
		found := false
		for _, s := range d.Jars {
			if s == st.Jar {
				found = true
			}
		}
		if !found {
			a.mu.Lock()
			a.state.Jar = ""
			a.mu.Unlock()
			a.saveState()
		}
	}
	a.mu.Lock()
	rconEnabled := a.det.RconEnabled
	rconPort := a.det.RconPort
	rconPass := a.det.RconPass
	a.mu.Unlock()
	if rconEnabled && rconPass != "" {
		port := rconPort
		if port == "" {
			port = "25575"
		}
		a.rconMu.Lock()
		if a.rcon != nil {
			a.rcon.Close()
		}
		a.rcon = NewRcon("127.0.0.1:"+port, rconPass)
		a.rconMu.Unlock()
	}
	return d
}

func (a *App) logLine(text string) {
	a.log.add(text)
	a.parseLine(text)
}

func (a *App) parseLine(text string) {
	if strings.Contains(text, "joined the game") {
		if m := reJoined.FindStringSubmatch(text); m != nil {
			name := m[1]
			a.playerMu.Lock()
			if a.players == nil {
				a.players = map[string]time.Time{}
			}
			a.players[name] = time.Now()
			a.playerMu.Unlock()
		}
	}
	if strings.Contains(text, "left the game") {
		if m := reLeft.FindStringSubmatch(text); m != nil {
			name := m[1]
			a.playerMu.Lock()
			delete(a.players, name)
			a.playerMu.Unlock()
		}
	}
	if strings.Contains(text, "players online") {
		if m := reList.FindStringSubmatch(text); m != nil {
			names := strings.Split(strings.TrimSpace(m[3]), ",")
			a.playerMu.Lock()
			if a.players == nil {
				a.players = map[string]time.Time{}
			}
			now := time.Now()
			keep := map[string]bool{}
			for _, n := range names {
				n = strings.TrimSpace(n)
				if n == "" {
					continue
				}
				keep[n] = true
				if _, ok := a.players[n]; !ok {
					a.players[n] = now
				}
			}
			// 只有确实读到了名字才清掉不在列表里的
			if len(keep) > 0 {
				for n := range a.players {
					if !keep[n] {
						delete(a.players, n)
					}
				}
			}
			a.playerMu.Unlock()
		}
	}
}

func (a *App) readStream(r interface{ Read([]byte) (int, error) }) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		a.logLine(sc.Text())
	}
}
