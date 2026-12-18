# ByebyeOCS-Lite

基于 [ByebyeOCS-Chaoxing](https://github.com/onprs/ByebyeOCS-Chaoxing) 与 [ByebyeOCS-Tiku](https://github.com/onprs/ByebyeOCS-Tiku) 构建的轻量级个人托管学习通刷课与题库系统。

单可执行文件开箱运行，内置 Web 控制台与单文件本地数据库，无需安装浏览器、外部数据库或 Node 运行环境。

## 功能概览

- **多账号并行托管**：支持同时托管多个学习通账号，统一同步课程目录、章节树与任务点进度。
- **原生 HTTP 高并发执行**：支持视频、音频、文档/阅读任务点按账号内任务点粒度并发推进，执行观察与平台独立核验分离，异常暂停或重启后自动断点续跑。
- **全自动章节测验**：支持测验读取、混淆字体还原、多协议大模型自动作答、确定性选项映射与防重复提交，支持按题重新查题。
- **内置多协议题库与精确缓存**：支持 OpenAI 兼容、Anthropic、Gemini 与 Ollama 模型，支持上游模型发现、连通性探测、图片/音频多模态槽位回退与精确答案缓存管理。
- **实时控制台与热调参**：支持 SSE 实时任务进度推流，支持运行中即时调整并发数与请求间隔；提供石墨、青禾、靛蓝三套配色及浅色/深色模式切换。
- **个人托管安全保护**：单管理员密码登录，学习通会话与大模型 API 密钥均在本地加密存储。

## 系统要求

- 从源码构建：Go `1.26+`、Node.js `20+`
- 容器运行：Docker `20+`

## 快速开始

### 方式一：下载预编译版本

从 [Releases](https://github.com/onprs/ByebyeOCS-Lite/releases) 下载对应系统架构的压缩包并解压运行：

```bash
# Linux / macOS 解压后直接启动（默认监听 127.0.0.1:8080，数据保存在 ./data）
tar -xzf byebyeocs-lite-v0.1.0-linux-amd64.tar.gz
./byebyeocs-lite
```

Windows 用户解压 zip 后双击或命令行执行 `byebyeocs-lite.exe`，启动后访问 `http://127.0.0.1:8080` 按页面提示设置管理员密码。

### 方式二：源码编译单二进制运行

```bash
git clone https://github.com/onprs/ByebyeOCS-Lite.git
cd ByebyeOCS-Lite

# 构建前端资源并编译单二进制
npm --prefix web ci
npm --prefix web run build
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/byebyeocs-lite ./cmd/byebyeocs-lite

# 启动服务（默认监听 127.0.0.1:8080，数据保存在 ./data）
./bin/byebyeocs-lite
```

启动后访问 `http://127.0.0.1:8080`，按页面提示设置管理员密码即可进入控制台。

### 方式三：Docker 运行

```bash
git clone https://github.com/onprs/ByebyeOCS-Lite.git
cd ByebyeOCS-Lite

docker build -f deploy/Dockerfile -t byebyeocs-lite:latest .
docker run -d --name byebyeocs-lite \
  -p 8080:8080 \
  -v byebyeocs_lite_data:/data \
  byebyeocs-lite:latest
```

可通过 `-e BYEBYEOCS_ADMIN_PASSWORD=你的初始密码` 在首次启动时预设管理员密码。

## 常用命令与配置

### 命令行参数

```bash
# 指定配置文件、监听地址或数据目录启动
./bin/byebyeocs-lite -config config.yaml -listen 0.0.0.0:8080 -data ./data

# 生成默认配置文件
./bin/byebyeocs-lite init-config -out config.yaml

# 重置管理员密码（重置后所有历史登录会话自动失效）
./bin/byebyeocs-lite reset-password -data ./data -password "你的新密码"

# 查看版本与命令帮助
./bin/byebyeocs-lite version
./bin/byebyeocs-lite --help
```

### 环境变量

| 环境变量 | 说明 | 默认值 |
| --- | --- | --- |
| `BYEBYEOCS_LISTEN` | 服务监听地址 | `127.0.0.1:8080` |
| `BYEBYEOCS_DATA_DIR` | 数据库与加密主密钥存放目录 | `./data` |
| `BYEBYEOCS_MASTER_KEY` | 自定义 64 位十六进制本地加密主密钥 | 自动生成在数据目录 |
| `BYEBYEOCS_MASTER_KEY_FILE` | 自定义本地主密钥文件路径 | `<data_dir>/master.key` |
| `BYEBYEOCS_SECURE_COOKIE` | 通过 HTTPS 反向代理暴露时设为 `true` | `false` |
| `BYEBYEOCS_TRUSTED_ORIGINS` | 反向代理自定义域名列表（逗号分隔） | 空 |
| `BYEBYEOCS_ADMIN_PASSWORD` | 首次启动自动初始化管理员密码（至少 8 位） | 空 |
| `BYEBYEOCS_ALLOW_FAKE_IP` | 透明代理 Fake-IP 环境下设为 `true` | `false` |
| `BYEBYEOCS_GLOBAL_CONCURRENCY` | 覆盖初始全局任务并发上限（1–256） | `16` |
| `BYEBYEOCS_PER_ACCOUNT_CONCURRENCY` | 覆盖初始单账号并发上限（1–64） | `4` |
| `BYEBYEOCS_TIKU_CONCURRENCY` | 覆盖初始题库查询并发上限（1–32） | `8` |

完整配置文件模板见 [configs/config.example.yaml](configs/config.example.yaml)，systemd 服务模板见 [deploy/byebyeocs-lite.service](deploy/byebyeocs-lite.service)。

## 使用流程

1. 首次打开 Web 控制台并设置管理员访问密码。
2. 在「账号与课程」页面添加学习通账号并同步课程目录。
3. 如需自动完成章节测验，在「题库与模型」页面添加上游大模型并配置默认作答槽位。
4. 在「学习计划」页面勾选课程与任务类型，创建计划后系统即在后台高并发推进并通过实时状态流展示进度。
5. 可在「系统设置」随时调整全局并发、单账号并发、请求间隔以及外观配色。

## 许可证

本项目采用 [MIT License](LICENSE)。
