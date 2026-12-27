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

// 入口：不再监听端口，也不再开浏览器，直接起一个原生窗口。
// 放的位置仍然是服务端根目录（fabric-server-launch.jar 同级）。

import (
	"os"
	"path/filepath"
	"time"
)

const (
	panelVer       = "2.0.0"
	panelTargetMod = "3.2.3"
)

func main() {
	base := "."
	if exe, err := os.Executable(); err == nil {
		base = filepath.Dir(exe)
	}
	if abs, err := filepath.Abs(base); err == nil {
		base = abs
	}

	if !singleInstance("HamRadioPanelWin32", wndClass, wndTitle) {
		return
	}

	app := &App{
		base:    base,
		log:     newLogBuf(5000),
		state:   loadState(base),
		players: map[string]time.Time{},
	}
	det := app.redetect()
	app.log.add("[panel] 面板启动（Windows 窗口版 " + panelVer + "），目录 " + base)
	if det.Error != "" {
		app.log.add("[panel] " + det.Error)
	} else {
		app.log.add("[panel] 启动脚本 " + det.Script + "，服务端 jar " + det.Jar + "，Java " + det.Java)
	}
	app.startScheduler()

	runUI(app)
}
