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
	"fmt"
	"strings"
	"time"
)

func (a *App) nextRunFor(t Task, from time.Time) time.Time {
	switch t.Mode {
	case "daily":
		hh, mm := 0, 0
		fmt.Sscanf(t.At, "%d:%d", &hh, &mm)
		if hh < 0 || hh > 23 {
			hh = 4
		}
		if mm < 0 || mm > 59 {
			mm = 0
		}
		loc := from.Location()
		n := time.Date(from.Year(), from.Month(), from.Day(), hh, mm, 0, 0, loc)
		if !n.After(from) {
			n = n.AddDate(0, 0, 1)
		}
		return n
	case "every":
		h := t.Every
		if h <= 0 {
			h = 6
		}
		// 从整点起算，找下一个 h 的整数倍
		base := time.Date(from.Year(), from.Month(), from.Day(), from.Hour(), 0, 0, 0, from.Location())
		for i := 0; i < 48; i++ {
			n := base.Add(time.Duration(i*h) * time.Hour)
			if n.After(from) {
				return n
			}
		}
		return from.Add(time.Duration(h) * time.Hour)
	case "interval":
		m := t.Minutes
		if m <= 0 {
			m = 30
		}
		return from.Add(time.Duration(m) * time.Minute)
	}
	return from.Add(24 * time.Hour)
}

func (a *App) startScheduler() {
	a.mu.Lock()
	for i := range a.state.Tasks {
		a.state.Tasks[i].nextRun = a.nextRunFor(a.state.Tasks[i], time.Now())
	}
	a.mu.Unlock()

	go func() {
		tick := time.NewTicker(10 * time.Second)
		defer tick.Stop()
		for range tick.C {
			now := time.Now()
			a.mu.Lock()
			var due []Task
			for i := range a.state.Tasks {
				t := &a.state.Tasks[i]
				if !t.Enabled {
					continue
				}
				if t.nextRun.IsZero() {
					t.nextRun = a.nextRunFor(*t, now)
					continue
				}
				if !now.Before(t.nextRun) {
					due = append(due, *t)
					t.nextRun = a.nextRunFor(*t, now)
				}
			}
			a.mu.Unlock()
			for _, t := range due {
				go a.runTask(t)
			}
		}
	}()
}

func (a *App) runTask(t Task) {
	var err error
	switch t.Kind {
	case "backup":
		err = a.createBackup(t.Name)
	case "restart":
		a.exec("say 服务器将在 30 秒后重启", "panel")
		time.Sleep(20 * time.Second)
		a.exec("say 服务器将在 10 秒后重启", "panel")
		time.Sleep(10 * time.Second)
		err = a.restart()
	case "stop":
		err = a.stop()
	case "command":
		_, err = a.exec(t.Text, "定时")
	case "broadcast":
		_, err = a.exec("say "+t.Text, "定时")
	default:
		err = fmt.Errorf("未知任务类型 %s", t.Kind)
	}
	res := "已完成"
	if err != nil {
		res = "失败：" + err.Error()
	}
	a.log.add("[定时] " + t.Name + " " + res)
	a.mu.Lock()
	for i := range a.state.Tasks {
		if a.state.Tasks[i].ID == t.ID {
			a.state.Tasks[i].LastRun = time.Now().Format("01-02 15:04")
			a.state.Tasks[i].LastRet = res
		}
	}
	a.mu.Unlock()
	a.saveState()
}

func (a *App) saveTask(t Task) (Task, error) {
	if strings.TrimSpace(t.Name) == "" {
		t.Name = "未命名"
	}
	switch t.Kind {
	case "backup", "restart", "command", "broadcast", "stop":
	default:
		return t, fmt.Errorf("不支持的类型")
	}
	switch t.Mode {
	case "daily":
		if t.At == "" {
			t.At = "04:00"
		}
	case "every":
		if t.Every <= 0 {
			t.Every = 6
		}
	case "interval":
		if t.Minutes <= 0 {
			t.Minutes = 60
		}
	default:
		return t, fmt.Errorf("不支持的周期")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if t.ID == 0 {
		var maxID int64
		for _, x := range a.state.Tasks {
			if x.ID > maxID {
				maxID = x.ID
			}
		}
		t.ID = maxID + 1
		t.Enabled = true
		a.state.Tasks = append(a.state.Tasks, t)
	} else {
		found := false
		for i := range a.state.Tasks {
			if a.state.Tasks[i].ID == t.ID {
				a.state.Tasks[i] = t
				found = true
			}
		}
		if !found {
			a.state.Tasks = append(a.state.Tasks, t)
		}
	}
	t.nextRun = a.nextRunFor(t, time.Now())
	for i := range a.state.Tasks {
		if a.state.Tasks[i].ID == t.ID {
			a.state.Tasks[i].nextRun = t.nextRun
		}
	}
	go a.saveState()
	return t, nil
}

func (a *App) deleteTask(id int64) {
	a.mu.Lock()
	out := a.state.Tasks[:0]
	for _, t := range a.state.Tasks {
		if t.ID != id {
			out = append(out, t)
		}
	}
	a.state.Tasks = out
	a.mu.Unlock()
	a.saveState()
}

func (a *App) tasksView() []map[string]any {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make([]map[string]any, 0, len(a.state.Tasks))
	for _, t := range a.state.Tasks {
		nr := ""
		if !t.nextRun.IsZero() {
			nr = t.nextRun.Format("01-02 15:04")
		}
		mode := t.Mode
		switch t.Mode {
		case "daily":
			mode = "每天 " + t.At
		case "every":
			mode = fmt.Sprintf("每 %d 小时", t.Every)
		case "interval":
			mode = fmt.Sprintf("每 %d 分钟", t.Minutes)
		}
		out = append(out, map[string]any{
			"id": t.ID, "name": t.Name, "kind": t.Kind, "mode": t.Mode, "modeText": mode,
			"at": t.At, "every": t.Every, "minutes": t.Minutes, "text": t.Text,
			"enabled": t.Enabled, "lastRun": t.LastRun, "lastResult": t.LastRet, "nextRun": nr,
		})
	}
	return out
}
