# README Check · README 自动体检

**新用户照着 README 操作，能把项目跑起来吗？** 输入一个公开 GitHub 仓库，README Check 会从文档中提取常见的安装、构建和测试命令，在临时 Docker 容器中逐条运行，显示结果、耗时和输出。

用 Go 标准库编写，提供简体中文网页、命令行和 JSON API。无需 GitHub 令牌或 AI 密钥。

> [!IMPORTANT]
> **只检查你信任的仓库。** 即使只运行允许列表中的命令，安装脚本和测试也可能执行仓库中的代码。Docker 不等于强隔离沙箱。网页和 API 没有身份验证，建议只在本机使用，不要直接暴露到公网。

## 快速开始

需要 Go 1.27 或更新版本、Git 和运行中的 Docker（Linux 容器）。当前用户需要有权执行 `docker run`。克隆仓库和首次拉取镜像需要主机联网。

```bash
git clone https://github.com/jianrenzhang/readme-checker.git
cd readme-checker
go build ./...
./readme-checker -addr 127.0.0.1:8080
```

打开 [本地网页](http://127.0.0.1:8080)，输入 `jianrenzhang/readme-checker` 或完整仓库网址，点击 **开始检查**。展开 **查看输出** 可以看到每一步的日志。

默认情况下，执行命令的容器不能联网。如果报告提示「需联网」，确认仓库可信后再勾选 **允许容器联网下载依赖** 并重试。该选项允许容器里的所有代码联网，不只限于下载依赖。

## 命令行与 API

在项目目录另开一个终端。命令行模式不需要启动网页服务，结果以 JSON 输出：

```bash
./readme-checker -repo jianrenzhang/readme-checker
```

需要联网时加 `-network`。要从其他工具调用已启动的网页服务，可以发送：

```bash
curl -sS http://127.0.0.1:8080/api/check \
  -H 'Content-Type: application/json' \
  -d '{"repository":"jianrenzhang/readme-checker","network":false}'
```

### 怎么读报告

例如，一份 Go 项目的 README 先下载依赖，再运行测试。断网时可能得到这样的结果（节选）：

```json
{
  "steps": [
    {"command": "go mod download", "status": "blocked"},
    {"command": "go test ./...", "status": "skipped"}
  ]
}
```

这里是依赖没能下载，**测试并未运行**，不能据此判断代码有问题。

| 状态 | 含义 |
| --- | --- |
| `passed` 通过 | 命令正常退出。 |
| `failed` 失败 | 命令报错、容器启动失败或超时。查看 `output` 区分原因。 |
| `blocked` 需联网 | 断网时检测到网络错误，后续支持的命令会跳过。 |
| `skipped` 未执行 | 命令不受支持，或前面的步骤需要联网。 |

接入 CI 时，请检查 `steps[].status`。**CLI 退出码为 0 或 HTTP 返回 200 只表示生成了报告**，不代表所有步骤都通过。服务一次只处理一个检查请求，忙时返回 HTTP 429。

## 支持哪些命令？

只读取默认分支根目录的 `README.md`（最大 128 KiB）。按下表顺序选择第一个匹配的项目类型，逐行匹配完整命令。

| 项目类型 | 根目录标志文件 | 可执行命令 |
| --- | --- | --- |
| Go | `go.mod` | `go mod download`、`go build ./...`、`go test ./...` |
| Node.js | `package.json` | `npm ci`、`npm install`、`npm run build`、`npm test` |
| Python | `pyproject.toml` 或 `requirements.txt` | `pip install -r requirements.txt`、`python -m pip install -r requirements.txt`、`pytest`、`python -m pytest` |

- 识别标记为 `bash`、`sh`、`shell`、`console`、`terminal` 或未标记语言的围栏代码块。每行写一条命令，不要用 `&&`、管道或续行符。
- 最多提取 100 行候选命令，最多执行 8 步，每步限时 90 秒。不支持的命令只单列前 5 条，其余合并显示，摘要按报告条目计数。
- 每步使用新容器，在仓库根目录执行。同一次检查共享工作目录和缓存，但不保留临时目录、环境变量变更或容器内安装的全局工具。

**用本项目试一下：** `go build ./...` 和下面的单元测试命令都在允许列表内；`git clone`、`cd` 和启动网页服务的命令会跳过。也可以在本地直接运行测试：

```bash
go test ./...
```
