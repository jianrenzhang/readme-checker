package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

type Step struct {
	Command    string `json:"command"`
	Status     string `json:"status"`
	Output     string `json:"output,omitempty"`
	DurationMS int64  `json:"durationMs,omitempty"`
}

type Report struct {
	Repository string `json:"repository"`
	Project    string `json:"project"`
	README     string `json:"readme"`
	Steps      []Step `json:"steps"`
	Summary    string `json:"summary"`
	Network    bool   `json:"network"`
}

var repoPattern = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,100}/[A-Za-z0-9_.-]{1,100}$`)
var fencePattern = regexp.MustCompile("^\\s*(`{3,}|~{3,})([^`~]*)$")

func parseRepository(input string) (string, error) {
	input = strings.TrimSpace(input)
	input = strings.TrimPrefix(input, "https://github.com/")
	input = strings.TrimSuffix(input, "/")
	input = strings.TrimSuffix(input, ".git")
	if !repoPattern.MatchString(input) || strings.Contains(input, "..") || strings.HasPrefix(input, ".") || strings.Contains(input, "/.") {
		return "", errors.New("请输入 GitHub 公共仓库地址，例如 https://github.com/owner/repo")
	}
	return input, nil
}

func projectType(dir string) (string, string) {
	for _, candidate := range []struct{ file, project, image string }{
		{"go.mod", "Go", "golang:1.27-bookworm"},
		{"package.json", "Node.js", "node:22-bookworm"},
		{"pyproject.toml", "Python", "python:3.12-slim"},
		{"requirements.txt", "Python", "python:3.12-slim"},
	} {
		if _, err := os.Stat(filepath.Join(dir, candidate.file)); err == nil {
			return candidate.project, candidate.image
		}
	}
	return "Unknown", ""
}

func extractCommands(readme string) []string {
	var commands []string
	inFence := false
	marker := ""
	isShell := false
	for _, line := range strings.Split(readme, "\n") {
		if match := fencePattern.FindStringSubmatch(line); match != nil {
			if !inFence {
				inFence = true
				marker = match[1][:1]
				lang := strings.ToLower(strings.TrimSpace(match[2]))
				isShell = lang == "" || lang == "bash" || lang == "sh" || lang == "shell" || lang == "console" || lang == "terminal"
			} else if strings.HasPrefix(match[1], marker) {
				inFence = false
			}
			continue
		}
		if !inFence || !isShell {
			continue
		}
		line = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "$ "))
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ">") {
			continue
		}
		commands = append(commands, line)
		if len(commands) == 100 {
			break
		}
	}
	return commands
}

func allowedCommand(project, line string) ([]string, bool) {
	if strings.ContainsAny(line, ";&|`$><\\\n\r") {
		return nil, false
	}
	fields := strings.Fields(line)
	if len(fields) == 0 || len(fields) > 8 {
		return nil, false
	}
	for _, item := range fields {
		if strings.HasPrefix(item, "-") && strings.Contains(item, "=") {
			return nil, false
		}
		if (strings.Contains(item, "..") && item != "./...") || strings.HasPrefix(item, "/") {
			return nil, false
		}
	}
	joined := strings.Join(fields, " ")
	switch project {
	case "Go":
		if joined == "go mod download" || joined == "go build ./..." || joined == "go test ./..." {
			return fields, true
		}
	case "Node.js":
		if joined == "npm ci" || joined == "npm install" || joined == "npm run build" || joined == "npm test" {
			return fields, true
		}
	case "Python":
		if joined == "pip install -r requirements.txt" || joined == "python -m pip install -r requirements.txt" || joined == "python -m pytest" || joined == "pytest" {
			return fields, true
		}
	}
	return nil, false
}

func clipped(output []byte) string {
	text := string(output)
	if len(text) > 4000 {
		text = text[:4000] + "\n…（输出已截断）"
	}
	return strings.TrimSpace(text)
}

func check(ctx context.Context, input string, network bool) (Report, error) {
	repo, err := parseRepository(input)
	if err != nil {
		return Report{}, err
	}
	report := Report{Repository: repo, Steps: []Step{}, Network: network}
	temp, err := os.MkdirTemp("", "readme-check-")
	if err != nil {
		return report, err
	}
	defer os.RemoveAll(temp)
	dir := filepath.Join(temp, "source")
	cacheDir := filepath.Join(temp, "cache")
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		return report, err
	}
	cloneCtx, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()
	clone := exec.CommandContext(cloneCtx, "git", "-c", "credential.helper=", "-c", "core.askPass=", "clone", "--depth", "1", "--single-branch", "https://github.com/"+repo+".git", dir)
	clone.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + temp, "GIT_CONFIG_GLOBAL=/dev/null", "GIT_TERMINAL_PROMPT=0", "GIT_ASKPASS=/bin/false"}
	if output, err := clone.CombinedOutput(); err != nil {
		return report, fmt.Errorf("无法克隆公共仓库：%s", clipped(output))
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return report, err
	}
	for _, entry := range entries {
		if strings.EqualFold(entry.Name(), "README.md") && !entry.IsDir() {
			report.README = entry.Name()
			break
		}
	}
	if report.README == "" {
		return report, errors.New("仓库根目录没有 README.md")
	}
	file, err := os.Open(filepath.Join(dir, report.README))
	if err != nil {
		return report, err
	}
	defer file.Close()
	buf, err := io.ReadAll(io.LimitReader(file, 128*1024+1))
	if err != nil {
		return report, err
	}
	if len(buf) > 128*1024 {
		return report, errors.New("README 超过 128 KB，暂不支持")
	}
	report.Project, _ = projectType(dir)
	commands := extractCommands(string(buf))
	if len(commands) == 0 {
		report.Summary = "未找到 Markdown shell 代码块中的命令"
		return report, nil
	}
	executed, shownUnsupported, hiddenUnsupported := 0, 0, 0
	dependencyBlocked := false
	for _, line := range commands {
		args, allowed := allowedCommand(report.Project, line)
		if !allowed {
			if shownUnsupported >= 5 {
				hiddenUnsupported++
				continue
			}
			shownUnsupported++
			report.Steps = append(report.Steps, Step{Command: line, Status: "skipped", Output: "未执行：只支持该语言的常见安装、构建与测试命令；不执行任意 shell 命令。"})
			continue
		}
		if executed >= 8 {
			continue
		}
		executed++
		if dependencyBlocked {
			report.Steps = append(report.Steps, Step{Command: line, Status: "skipped", Output: "前一步依赖下载需要联网，后续步骤暂不运行。"})
			continue
		}
		step := runSandbox(ctx, dir, cacheDir, report.Project, args, network)
		if step.Status == "blocked" {
			dependencyBlocked = true
		}
		report.Steps = append(report.Steps, step)
	}
	if hiddenUnsupported > 0 {
		report.Steps = append(report.Steps, Step{Command: fmt.Sprintf("另有 %d 条不受支持的命令", hiddenUnsupported), Status: "skipped", Output: "仅展示前 5 条未执行命令。"})
	}
	passed, failed, blocked, skipped := 0, 0, 0, 0
	for _, step := range report.Steps {
		switch step.Status {
		case "passed":
			passed++
		case "failed":
			failed++
		case "blocked":
			blocked++
		default:
			skipped++
		}
	}
	report.Summary = fmt.Sprintf("通过 %d · 失败 %d · 需联网 %d · 未执行 %d", passed, failed, blocked, skipped)
	return report, nil
}

func runSandbox(parent context.Context, dir, cacheDir, project string, args []string, network bool) Step {
	step := Step{Command: strings.Join(args, " "), Status: "failed"}
	_, image := projectType(dir)
	if image == "" {
		step.Status = "skipped"
		step.Output = "暂不支持此项目类型"
		return step
	}
	ctx, cancel := context.WithTimeout(parent, 90*time.Second)
	defer cancel()
	start := time.Now()
	name := fmt.Sprintf("readmecheck-%d", start.UnixNano())
	netMode := "none"
	if network {
		netMode = "bridge"
	}
	dockerArgs := []string{"run", "--rm", "--name", name, "-u", fmt.Sprintf("%d:%d", os.Getuid(), os.Getgid()), "--network", netMode, "--memory", "1536m", "--cpus", "1", "--pids-limit", "128", "--security-opt", "no-new-privileges", "--cap-drop", "ALL", "--read-only", "--tmpfs", "/tmp:rw,exec,nosuid,size=512m", "-e", "HOME=/tmp", "-e", "GOPATH=/cache/gopath", "-e", "GOCACHE=/cache/go-cache", "-e", "npm_config_cache=/cache/npm-cache", "-e", "PIP_CACHE_DIR=/cache/pip-cache", "-v", cacheDir + ":/cache:rw", "-v", dir + ":/workspace:rw", "-w", "/workspace", image}
	dockerArgs = append(dockerArgs, args...)
	cmd := exec.CommandContext(ctx, "docker", dockerArgs...)
	output, err := cmd.CombinedOutput()
	step.DurationMS = time.Since(start).Milliseconds()
	step.Output = clipped(output)
	if ctx.Err() != nil {
		cleanup, cancelCleanup := context.WithTimeout(context.Background(), 5*time.Second)
		exec.CommandContext(cleanup, "docker", "rm", "-f", name).Run()
		cancelCleanup()
		step.Output = "运行超时或请求已取消（每步限时 90 秒）。\n" + step.Output
	} else if err != nil && step.Output == "" {
		step.Output = err.Error()
	}
	if err == nil {
		step.Status = "passed"
		if step.Output == "" {
			step.Output = "成功（无输出）"
		}
	} else if !network && (strings.Contains(step.Output, "network is unreachable") || strings.Contains(step.Output, "Network is unreachable") || strings.Contains(step.Output, "ENETUNREACH") || strings.Contains(step.Output, "ENOTFOUND") || strings.Contains(step.Output, "Temporary failure in name resolution")) {
		step.Status = "blocked"
		step.Output = "依赖下载需要联网；此步骤未能验证。对可信仓库，可勾选“允许容器联网下载依赖”后重试。\n" + step.Output
	}
	return step
}
