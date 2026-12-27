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
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"time"
)

// ProcStatus 是给前台看的状态。
type ProcStatus struct {
	Running   bool   `json:"running"`
	Starting  bool   `json:"starting"`
	Stopping  bool   `json:"stopping"`
	PID       int    `json:"pid"`
	UptimeSec int64  `json:"uptimeSec"`
	MemKB     int    `json:"memKB"`
	ExitCode  int    `json:"exitCode"`
	Command   string `json:"command"`
}

func (a *App) status() ProcStatus {
	a.mu.Lock()
	st := ProcStatus{
		Running:  a.running,
		Starting: a.starting,
		Stopping: a.stopping,
		PID:      a.pid,
		ExitCode: a.exitCode,
	}
	started := a.startedAt
	running := a.running
	pid := a.pid
	a.mu.Unlock()
	if running && !started.IsZero() {
		st.UptimeSec = int64(time.Since(started).Seconds())
	}
	if running && pid > 0 {
		st.MemKB = memKB(pid)
	}
	return st
}

func (a *App) launchCommand() ([]string, string, error) {
	a.mu.Lock()
	script := a.state.StartScript
	if script == "" {
		script = a.det.Script
	}
	jar := a.state.Jar
	if jar == "" {
		jar = a.det.Jar
	}
	java := a.det.Java
	low := a.det.JavaLow
	a.mu.Unlock()

	if script != "" {
		args := shellForScript(script)
		return args, strings.Join(args, " "), nil
	}
	if jar == "" {
		return nil, "", errors.New("没有启动脚本，也没有可用的服务端 jar")
	}
	if java == "" {
		return nil, "", errors.New("没有可用的 Java")
	}
	if low {
		return nil, "", errors.New("检测到的 Java 版本低于 25，Minecraft 26.2 需要 Java 25")
	}
	args := []string{java, "-Xms2G", "-Xmx6G", "-jar", jar, "nogui"}
	return args, strings.Join(args, " "), nil
}

func (a *App) start() error {
	a.startMu.Lock()
	defer a.startMu.Unlock()

	a.mu.Lock()
	if a.running || a.starting {
		a.mu.Unlock()
		return errors.New("已经在运行或正在启动")
	}
	a.starting = true
	a.mu.Unlock()

	args, shown, err := a.launchCommand()
	if err != nil {
		a.mu.Lock()
		a.starting = false
		a.mu.Unlock()
		return err
	}

	cmd := exec.Command(args[0], args[1:]...)
	cmd.Dir = a.base
	hideWindow(cmd)

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		a.mu.Lock()
		a.starting = false
		a.mu.Unlock()
		return err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		a.mu.Lock()
		a.starting = false
		a.mu.Unlock()
		return err
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		a.mu.Lock()
		a.starting = false
		a.mu.Unlock()
		return err
	}

	if err := cmd.Start(); err != nil {
		a.mu.Lock()
		a.starting = false
		a.mu.Unlock()
		return fmt.Errorf("启动失败：%v", err)
	}

	a.mu.Lock()
	a.proc = cmd
	a.pid = cmd.Process.Pid
	a.running = true
	a.starting = false
	a.stopping = false
	a.startedAt = time.Now()
	a.exitCode = 0
	a.stdin = stdin
	a.mu.Unlock()

	a.log.add(fmt.Sprintf("[panel] 启动命令：%s", shown))
	go a.readStream(stdout)
	go a.readStream(stderr)
	go a.waitProc(cmd)
	return nil
}

func (a *App) waitProc(cmd *exec.Cmd) {
	err := cmd.Wait()
	code := 0
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		} else {
			code = -1
		}
	}
	a.mu.Lock()
	a.running = false
	a.starting = false
	a.stopping = false
	a.exitCode = code
	a.pid = 0
	a.stdin = nil
	a.proc = nil
	started := a.startedAt
	a.startedAt = time.Time{}
	auto := a.state.AutoRestart
	a.mu.Unlock()

	a.playerMu.Lock()
	a.players = map[string]time.Time{}
	a.playerMu.Unlock()

	a.log.add(fmt.Sprintf("[panel] 进程退出，退出码 %d，运行 %s", code, time.Since(started).Round(time.Second)))
	a.lastExitTime(time.Now(), code, auto)
}

func (a *App) lastExitTime(t time.Time, code int, auto bool) {
	if !auto || code == 0 {
		return
	}
	a.mu.Lock()
	if time.Since(a.crashWindow) > 5*time.Minute {
		a.crashWindow = a.lastExit
	}
	if a.crashWindow.IsZero() || time.Since(a.crashWindow) > 5*time.Minute {
		a.crashWindow = t
		a.crashCount = 0
	}
	a.crashCount++
	count := a.crashCount
	a.lastExit = t
	a.mu.Unlock()
	if count > 3 {
		a.log.add("[panel] 5 分钟内已崩溃 3 次，停止自动重启，请查看日志")
		return
	}
	a.log.add(fmt.Sprintf("[panel] 检测到异常退出，%d 秒后自动重启（第 %d 次）", 8, count))
	go func() {
		time.Sleep(8 * time.Second)
		if err := a.start(); err != nil {
			a.log.add("[panel] 自动重启失败：" + err.Error())
		}
	}()
}

func (a *App) stop() error {
	a.mu.Lock()
	running := a.running
	a.mu.Unlock()
	if !running {
		return errors.New("当前没有在运行")
	}
	a.mu.Lock()
	a.stopping = true
	a.mu.Unlock()
	if _, err := a.exec("stop", "panel"); err != nil {
		a.log.add("[panel] 发送 stop 失败，直接结束进程：" + err.Error())
		a.kill()
		return nil
	}
	go func() {
		for i := 0; i < 45; i++ {
			time.Sleep(time.Second)
			a.mu.Lock()
			running := a.running
			a.mu.Unlock()
			if !running {
				return
			}
		}
		a.log.add("[panel] 45 秒未退出，强制结束")
		a.kill()
	}()
	return nil
}

func (a *App) kill() {
	a.mu.Lock()
	pid := a.pid
	a.mu.Unlock()
	if pid > 0 {
		killTree(pid)
	}
}

func (a *App) restart() error {
	a.mu.Lock()
	running := a.running
	a.mu.Unlock()
	if running {
		if err := a.stop(); err != nil {
			return err
		}
		// 等它真的停下来再拉起来
		go func() {
			for i := 0; i < 60; i++ {
				time.Sleep(time.Second)
				a.mu.Lock()
				r := a.running
				a.mu.Unlock()
				if !r {
					if err := a.start(); err != nil {
						a.log.add("[panel] 重启失败：" + err.Error())
					}
					return
				}
			}
		}()
		return nil
	}
	return a.start()
}

// exec 发一条命令，优先 RCON（能拿回显），否则写进控制台标准输入。
func (a *App) exec(cmd, source string) (string, error) {
	cmd = strings.TrimSpace(cmd)
	if cmd == "" {
		return "", errors.New("命令为空")
	}
	cmd = strings.TrimPrefix(cmd, "/")
	a.audit(source, cmd)

	a.rconMu.Lock()
	rc := a.rcon
	a.rconMu.Unlock()
	if rc != nil {
		if out, err := rc.Cmd(cmd); err == nil {
			// RCON 的回显也喂给日志解析，玩家增减不会漏
			for _, line := range strings.Split(out, "\n") {
				a.parseLine(line)
			}
			return out, nil
		} else {
			a.rconMu.Lock()
			if a.rcon == rc {
				a.rcon = nil
			}
			a.rconMu.Unlock()
		}
	}

	a.mu.Lock()
	stdin := a.stdin
	running := a.running
	a.mu.Unlock()
	if !running || stdin == nil {
		return "", errors.New("服务器没在运行，或控制台输入不可用")
	}
	if _, err := io.WriteString(stdin, cmd+"\n"); err != nil {
		return "", err
	}
	return "", nil
}
