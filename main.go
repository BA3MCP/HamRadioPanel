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
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"
)

const (
	panelVer       = "1.0.1"
	panelTargetMod = "3.2.3"
)

var panelPort = 8620

func main() {
	port := flag.Int("port", 0, "面板端口，默认读 panel-state.json")
	noBrowser := flag.Bool("nobrowser", false, "启动后不自动打开浏览器")
	flag.Parse()

	base := "."
	if exe, err := os.Executable(); err == nil {
		base = filepath.Dir(exe)
	}
	if abs, err := filepath.Abs(base); err == nil {
		base = abs
	}

	// 出错也留一份痕迹，便于用户回看
	if f, err := os.OpenFile(filepath.Join(base, "panel.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0644); err == nil {
		log.SetOutput(f)
		log.SetFlags(log.LstdFlags)
	} else {
		log.SetOutput(os.Stderr)
	}

	app := &App{
		base:    base,
		log:     newLogBuf(5000),
		state:   loadState(base),
		players: map[string]time.Time{},
	}
	det := app.redetect()
	app.log.add("[panel] 面板启动，目录 " + base)
	if det.Error != "" {
		app.log.add("[panel] " + det.Error)
	} else {
		app.log.add(fmt.Sprintf("[panel] 启动脚本 %s，服务端 jar %s，Java %s", det.Script, det.Jar, det.Java))
	}
	app.startScheduler()

	// 已经有一个面板在跑，就直接打开它，别开第二个
	firstPort := app.state.PanelPort
	if firstPort == 0 {
		firstPort = 8620
	}
	for i := 0; i < 3; i++ {
		p := firstPort + i
		if resp, err := probePanel(p); err == nil {
			if !*noBrowser {
				openBrowser(resp)
			}
			return
		}
	}

	panelPort = app.state.PanelPort
	if panelPort == 0 {
		panelPort = 8620
	}
	if *port > 0 {
		panelPort = *port
	}

	var ln net.Listener
	var err error
	for i := 0; i < 20; i++ {
		p := panelPort + i
		ln, err = net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(p))
		if err == nil {
			panelPort = p
			break
		}
	}
	if ln == nil {
		app.log.add("[panel] 端口被占满，无法启动：" + err.Error())
		os.Exit(1)
	}

	if panelPort != app.state.PanelPort {
		app.state.PanelPort = panelPort
		app.saveState()
	}

	url := "http://127.0.0.1:" + strconv.Itoa(panelPort)
	app.log.add("[panel] 面板地址 " + url)
	fmt.Println("HamRadioPanel 已启动：" + url)
	fmt.Println("关闭这个窗口不会停止面板，请在面板页里点「退出面板」。")

	h := &handler{app: app}
	srv := &http.Server{
		Handler:           h.routes(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		if !*noBrowser {
			time.Sleep(600 * time.Millisecond)
			openBrowser(url)
		}
	}()
	if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
		app.log.add("[panel] 服务退出：" + err.Error())
	}
}

// 让 exec 包在 windowsgui 构建下不被裁掉（os/exec 在别处已用）。
var _ = exec.Command

// probePanel 判断端口上是不是已经在跑本面板。
func probePanel(port int) (string, error) {
	url := "http://127.0.0.1:" + strconv.Itoa(port) + "/api/ping"
	client := &http.Client{Timeout: 700 * time.Millisecond}
	resp, err := client.Get(url)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var body struct {
		App string `json:"app"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return "", err
	}
	if body.App != "HamRadioPanel" {
		return "", fmt.Errorf("端口上不是面板")
	}
	return "http://127.0.0.1:" + strconv.Itoa(port), nil
}
