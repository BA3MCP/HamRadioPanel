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
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Detect 是一次探测的结果，界面「自检」页直接展示它。
type Detect struct {
	ServerDir   string `json:"serverDir"`
	Script      string `json:"script"`
	Scripts     []string `json:"scripts"`
	Jar         string `json:"jar"`
	Jars        []string `json:"jars"`
	Java        string `json:"java"`
	JavaVersion string `json:"javaVersion"`
	JavaMajor   int    `json:"javaMajor"`
	JavaLow     bool   `json:"javaLow"`
	JavaTried   []string `json:"javaTried"`
	Port        string `json:"port"`
	LevelName   string `json:"levelName"`
	Motd        string `json:"motd"`
	RconEnabled bool   `json:"rconEnabled"`
	RconPort    string `json:"rconPort"`
	RconPass    string `json:"rconPass"`
	ModName     string `json:"modName"`
	ServerPort  int    `json:"serverPort"`
	PortBusy    bool   `json:"portBusy"`
	ModVersion  string `json:"modVersion"`
	FreeSpace   int64  `json:"freeSpace"`
	BackupFree  int64  `json:"backupFree"`
	Error       string `json:"error"`
}

var jarServerFirst = []string{"fabric-server-launch.jar", "server.jar", "paper.jar", "purpur.jar", "forge.jar", "neoforge.jar"}

func listByExt(dir string, exts ...string) []string {
	var out []string
	ents, err := os.ReadDir(dir)
	if err != nil {
		return out
	}
	for _, e := range ents {
		if e.IsDir() {
			continue
		}
		low := strings.ToLower(e.Name())
		for _, x := range exts {
			if strings.HasSuffix(low, x) {
				out = append(out, e.Name())
				break
			}
		}
	}
	sort.Strings(out)
	return out
}

// pickScript 优先挑名字里含 start/run/启动/开服 的批处理，其次取唯一的那个。
func pickScript(names []string) string {
	best, bestScore := "", -1
	for _, n := range names {
		low := strings.ToLower(n)
		score := 0
		switch {
		case strings.Contains(low, "start"):
			score = 4
		case strings.Contains(low, "run"):
			score = 3
		case strings.Contains(n, "启动"), strings.Contains(n, "开服"):
			score = 4
		}
		if score > bestScore {
			best, bestScore = n, score
		}
	}
	if best == "" && len(names) > 0 {
		best = names[0]
	}
	return best
}

func pickJar(jars []string) string {
	for _, want := range jarServerFirst {
		for _, j := range jars {
			if strings.EqualFold(j, want) {
				return j
			}
		}
	}
	for _, j := range jars {
		if strings.Contains(strings.ToLower(j), "server") {
			return j
		}
	}
	if len(jars) > 0 {
		return jars[0]
	}
	return ""
}

// javaMajor 跑一次 java -version，从输出里取主版本号。
func javaMajor(path string) (int, string) {
	c := exec.Command(path, "-version")
	hideWindow(c)
	out, err := c.CombinedOutput()
	if err != nil && len(out) == 0 {
		return 0, ""
	}
	text := string(out)
	re := regexp.MustCompile(`version "([^"]+)"`)
	ver := ""
	if m := re.FindStringSubmatch(text); len(m) > 1 {
		ver = m[1]
	}
	first := ver
	if i := strings.IndexAny(first, ".-+"); i > 0 {
		first = first[:i]
	}
	major, _ := strconv.Atoi(first)
	if major == 1 { // 1.8.x 这种旧写法
		parts := strings.Split(ver, ".")
		if len(parts) > 1 {
			major, _ = strconv.Atoi(parts[1])
		}
	}
	return major, strings.TrimSpace(strings.SplitN(text, "\n", 2)[0])
}

// findJava 依次试候选，优先主版本 25，其次最高的版本。
func findJava() (path string, major int, version string, low bool, tried []string) {
	var cands []string
	seen := map[string]bool{}
	add := func(p string) {
		if p == "" {
			return
		}
		p = filepath.Clean(p)
		key := strings.ToLower(p)
		if seen[key] {
			return
		}
		if st, err := os.Stat(p); err != nil || st.IsDir() {
			return
		}
		seen[key] = true
		cands = append(cands, p)
	}
	if jh := os.Getenv("JAVA_HOME"); jh != "" {
		add(filepath.Join(jh, "bin", "java.exe"))
		add(filepath.Join(jh, "bin", "java"))
	}
	for _, p := range javaFromRegistry() {
		add(p)
	}
	add(lookupPATHJava())
	for _, dir := range javaDirs() {
		add(dir)
	}
	bestPath, bestMajor, bestVer := "", 0, ""
	for _, c := range cands {
		m, v := javaMajor(c)
		if m == 0 {
			continue
		}
		tried = append(tried, fmt.Sprintf("%s (%d)", c, m))
		if m >= 25 {
			return c, m, v, false, tried
		}
		if m > bestMajor {
			bestPath, bestMajor, bestVer = c, m, v
		}
	}
	if bestPath != "" {
		return bestPath, bestMajor, bestVer, bestMajor < 25, tried
	}
	return "", 0, "", true, tried
}

func lookupPATHJava() string {
	out, err := hiddenCmd("where", "java").Output()
	if err != nil {
		return ""
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) == 0 {
		return ""
	}
	return strings.TrimSpace(lines[0])
}

// readProps 解析 server.properties，返回有序键值对与键顺序。
func readProps(dir string) (map[string]string, []string) {
	m := map[string]string{}
	var order []string
	data, err := os.ReadFile(filepath.Join(dir, "server.properties"))
	if err != nil {
		return m, order
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimRight(line, "\r")
		trim := strings.TrimSpace(line)
		if trim == "" || strings.HasPrefix(trim, "#") {
			continue
		}
		i := strings.Index(trim, "=")
		if i < 0 {
			continue
		}
		k := trim[:i]
		v := trim[i+1:]
		m[k] = strings.ReplaceAll(v, `\:`, ":")
		order = append(order, k)
	}
	return m, order
}

// writeProps 只覆盖给定的键，其它行原样保留；缺失的键追加到末尾。
func writeProps(dir string, updates map[string]string) error {
	path := filepath.Join(dir, "server.properties")
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	lines := strings.Split(text, "\n")
	done := map[string]bool{}
	for i, line := range lines {
		trim := strings.TrimSpace(line)
		if trim == "" || strings.HasPrefix(trim, "#") {
			continue
		}
		j := strings.Index(trim, "=")
		if j < 0 {
			continue
		}
		k := trim[:j]
		if v, ok := updates[k]; ok {
			lines[i] = k + "=" + strings.ReplaceAll(v, ":", `\:`)
			done[k] = true
		}
	}
	var keys []string
	for k := range updates {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if done[k] {
			continue
		}
		lines = append(lines, k+"="+strings.ReplaceAll(updates[k], ":", `\:`))
	}
	out := strings.Join(lines, "\n")
	return os.WriteFile(path, []byte(out), 0644)
}

// modMeta 从 jar 里的 fabric.mod.json 读 id/name/version/environment。
type modMeta struct {
	ID          string
	Name        string
	Version     string
	Environment string
	OK          bool
}

func readModMeta(path string) modMeta {
	r, err := zip.OpenReader(path)
	if err != nil {
		return modMeta{}
	}
	defer r.Close()
	for _, f := range r.File {
		if f.Name != "fabric.mod.json" {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return modMeta{}
		}
		var raw struct {
			ID          string `json:"id"`
			Name        string `json:"name"`
			Version     string `json:"version"`
			Environment string `json:"environment"`
		}
		err = json.NewDecoder(rc).Decode(&raw)
		rc.Close()
		if err != nil {
			return modMeta{}
		}
		return modMeta{ID: raw.ID, Name: raw.Name, Version: raw.Version, Environment: raw.Environment, OK: true}
	}
	return modMeta{}
}

// mainModVersion 找 mods 里 id 为 hamradio 的包，取版本用于顶栏。
func mainModVersion(dir string) (string, string) {
	modsDir := filepath.Join(dir, "mods")
	ents, err := os.ReadDir(modsDir)
	if err != nil {
		return "", ""
	}
	for _, e := range ents {
		if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".jar") {
			continue
		}
		m := readModMeta(filepath.Join(modsDir, e.Name()))
		if m.OK && m.ID == "hamradio" {
			return m.Name, m.Version
		}
	}
	return "", ""
}

func scanServer(dir string) Detect {
	d := Detect{ServerDir: dir}
	scripts := listByExt(dir, scriptExts()...)
	d.Scripts = scripts
	d.Script = pickScript(scripts)
	jars := listByExt(dir, ".jar")
	var serverJars []string
	for _, j := range jars {
		if strings.Contains(strings.ToLower(j), "installer") || strings.Contains(strings.ToLower(j), "sources") {
			continue
		}
		serverJars = append(serverJars, j)
	}
	d.Jars = serverJars
	d.Jar = pickJar(serverJars)
	if p, m, v, low, tried := findJava(); p != "" {
		d.Java, d.JavaMajor, d.JavaVersion, d.JavaLow = p, m, v, low
		d.JavaTried = tried
	} else {
		d.JavaLow = true
		d.JavaTried = tried
	}
	props, _ := readProps(dir)
	d.Port = props["server-port"]
	d.LevelName = props["level-name"]
	if d.LevelName == "" {
		d.LevelName = "world"
	}
	d.Motd = props["motd"]
	d.RconEnabled = strings.EqualFold(props["enable-rcon"], "true")
	d.RconPort = props["rcon.port"]
	d.RconPass = props["rcon.password"]
	d.ModName, d.ModVersion = mainModVersion(dir)
	d.ServerPort, _ = strconv.Atoi(props["server-port"])
	if d.ServerPort == 0 {
		d.ServerPort = 25565
	}
	d.PortBusy = portOpen(d.ServerPort)
	d.FreeSpace = freeSpace(dir)
	d.BackupFree = freeSpace(filepath.Join(dir, "panel-backups"))
	if len(d.Jars) == 0 && d.Script == "" {
		d.Error = "没找到启动脚本或服务端 jar，请确认 exe 放在服务端根目录"
	} else if d.Java == "" {
		d.Error = "没找到可用的 Java，请安装 Java 25 或放置 panel.json 指定路径"
	}
	return d
}
