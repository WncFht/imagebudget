# ImageBudget 中文指南

macOS 与 Linux 上的本地 Responses 图片适配器。面向已经配置自定义 HTTP provider 的 Codex CLI、VS Code Codex 扩展和桌面端。只处理工具返回的部分 PNG，所有模型参数和消息保持原顺序。单个程序管理一个上游，不要求有 ccLoad。

当前为候选版，推荐从源码构建。真实模型测试只覆盖少量合成样本，无法保证所有渠道的模型缓存命中率或视觉任务准确率。详见 [测试报告](tests.zh-CN.md)。

## 性能实测

在 Apple M4 上用 8 张 1280 × 720 合成工具图和一次文字追问测试。默认模式下，9 次 HTTP 请求的正文总量从 58.73 MB 降至 16.69 MB，减少 **71.6%**。8 张图均保留原尺寸，36 次重放的图片字节均与首次处理后相同。

![HTTP 全量历史和实验版 WebSocket 增量输入各自开启优化前后的累计正文大小](bench/payload.svg)

图中每组内比较直连与优化结果。[WebSocket](websocket.md) 已合入主线，仅限前台显式开启。测量位置是本机测试服务的接收端，未调用模型。工具图均为 high，默认保护的 original 图片不参与有损优化。详见[基准方法和复现命令](../bench/README.md)。

## 先选择运行模式

| 环境 | 推荐 |
|---|---|
| 单用户 Mac | 在登录的图形用户下使用 install，launchd 托管 |
| Linux 用户环境 | 使用 install，需要运行中的 systemd 用户管理器 |
| 无 systemd 的 Linux 容器 | 用 serve 交给已有容器管理器，或保持前台运行。独立配置可再用 install --external |
| 多主机共享 CODEX_HOME | 不用全局 install。每个主机独立提供服务，先用可选 profile。GUI 若只能读共享默认配置，需要每个主机都具备相同端口、同一目标的可靠托管，或为各主机提供独立配置 |
| 内置 ChatGPT 登录、没有明确自定义 base_url、必须用 WebSocket | 维持直连，安装器不会自动改写这种配置 |

使用同一配置和 provider 的 CLI、扩展、App 可以共用同一路由。Remote SSH 要确认实际运行 Codex 的主机。CLI profile 不会自动传递给图形客户端。扩展可通过 Codex Settings → Open config.toml 查看配置入口。[配置说明](https://learn.chatgpt.com/docs/config-file/config-basic)和[网关说明](https://learn.chatgpt.com/docs/enterprise/connect-to-a-gateway)。

## 安装

可从[候选版本页面](https://github.com/WncFht/imagebudget/releases/tag/v0.2.0-rc.2)下载对应架构的压缩包，解压后直接执行 ./imagebudget install --dry-run。候选版未签名。若自行编译，请使用 Go 1.27.4 或更新版本与 make。以下命令构建并检查配置，不会启动后台服务。

```sh
git clone https://github.com/WncFht/imagebudget.git
cd imagebudget
make build
cd bin
./imagebudget version
./imagebudget install --dry-run
```

保留这个程序以便停用和回滚。以下命令从 bin 目录或解压后的程序目录执行。

在没有运行中任务的时间窗口，选下列一种模式安装。模式由启动参数确定。切换模式时，先卸载当前版本再重装。

```sh
# 只做统计，发送原请求。用于首次检查连接
./imagebudget install --observe

# 日常保守模式，保护 original 和用户附件
./imagebudget install

# 明确允许工具的 original PNG 从第一次提交就重新编码
./imagebudget install --include-original
```

三条命令互斥。不要连续执行。若大图全标为 original，保守模式可能一张也不改。观察模式也会检查端点与请求大小。不要在同一条长会话中频繁切换模式。启用新策略可能使旧会话已缓存前缀首次失配，新会话更适合开始验证。

安装器读取 CODEX_HOME/config.toml，默认 ~/.codex/config.toml。仅支持具有单行 base_url 的自定义 Responses provider。先检查端口、创建用户服务并确认本机服务参数匹配，再替换这一项。只保存原始地址、原字段字面值和运行参数，不复制整份配置。进程与状态位于 ~/.local/share/imagebudget，服务文件位于 ~/Library/LaunchAgents 或 ~/.config/systemd/user。每个 HOME 一份托管状态。使用自定义 XDG 路径或共享 HOME 时优先选择外部托管。不要用 sudo。

安装后重启相应客户端，新建一个无敏感内容的任务，分别运行以下命令。确认 requests 计数确实增加。若没有增加，检查实际配置、provider、是否有项目级覆盖或远程运行时。

```sh
./imagebudget doctor
./imagebudget status
```

doctor 只校验已记录的配置和本机服务，不能证明上游可用或任一具体客户端的路由。requests 是本机看到的 Responses 请求次数，rewrites 是本机改写请求数，local_hits 是图片变换缓存命中次数，包含无需改图的已缓存决定，over_target 是超过提醒值的次数。计数随进程重启清零。

## 停用、升级及恢复

```sh
./imagebudget disable
./imagebudget enable
./imagebudget uninstall
```

分别用于停用、再次启用、卸载。停用与卸载先恢复原地址，再停止托管服务。每次切换后重启客户端。若有人修改了相同字段，程序拒绝覆盖。不要在上游请求尚未完成时停用，服务停止最多等待 30 秒。代理意外停止时仍指向它的客户端无法自动切回直连。可以运行 disable，或核对私有 state.json 的 Upstream 与原配置，手动恢复正确的 base_url。不要对外分享这个文件。

已托管版本升级时保留旧二进制，在另一个目录解压并检查新版本。先用旧程序 disable，再运行新程序 update、enable、doctor。update 只原子替换已停用状态下的服务副本，不联网，不自动启动。出现问题时先确认已停用，再用旧程序 update、enable，或继续直连。未提供从 0.1 前台版自动迁移的功能，必须先恢复真实上游，防止把旧代理当成新上游。

## 手动与容器模式

```sh
./imagebudget serve --upstream https://example.org/v1 --port 17891 --budget-mib 12
```

示例域名必须换成实际 API 基址，保留路径。已有网关时可用本机 HTTP 上游，远程上游要求 HTTPS。不要把密钥写在命令行、URL 或配置示例中。客户端继续负责鉴权，正常请求头会经本机转发。服务仅绑定 127.0.0.1，不要暴露端口或在不可信共享网络环境使用。

CLI 临时接入可以复制 examples/imagebudget.config.toml 到 CODEX_HOME，替换为当前提供方 ID，运行 codex --profile imagebudget。不要覆盖已有文件。独立 GUI 配置可用 install --external 绑定已经运行的 serve，地址、预算、端口、缓存、观察及图片策略必须匹配。外部服务必须独立管理。停用或卸载只恢复客户端配置，不会终止外部服务。对于共享目录，即使使用 --external 也会修改共享配置。

离线检查可用 ./imagebudget check --include-original < request.json，输入必须是单个已解压的 Responses JSON。不会输出原图或请求正文。

## WebSocket 实验模式

仅用于支持 Responses WebSocket 的上游。前台运行 `./imagebudget serve --websocket --port 17892 --upstream https://example.org/v1`，先替换示例上游地址。将[独立试用配置](../examples/ib-ws.config.toml)放在实际 CODEX_HOME 下，替换提供方 ID，再执行 `codex --profile ib-ws`。不带此 profile 时继续使用原配置。托管服务仍使用 HTTP。增量续接依赖上游支持，网关在下一跳可能改用 HTTP。

## 图片策略、缓存与边界

- 默认仅对工具结果内联的较大 PNG 尝试重编码。小于 256 KiB 的图片 URL、用户附件、现有 JPEG、低细节模式、远程引用、非不透明图、动画、部分色彩与方向元数据均跳过。每图 URL 最大 24 MiB、最大单边 8192、最多 1200 万像素。跳过意味着原样保留。
- 从原图分别尝试 JPEG 91 和 95。至少节省 25% 且解码后通过全图及局部 RGB 均方误差检查才替换。全图 MSE 上限 25，32×32 区块 MSE 上限 144。尺寸、detail、调用 ID 和上下文参数均保留。JPEG 有损，科研图、小字、像素与颜色敏感工作优先用直连或观察模式。
- 图片决定仅依赖内容与固定策略。新增后续消息、总大小变化、缓存淘汰不会主动改变旧图。不会为了达标删图、降分辨率或跨轮切换编码。--budget-mib 是诊断提醒值，默认 12 MiB，并非硬性压缩保证。之前 0.1 的 --allow-old-original 已撤销。
- 默认本机 LRU 最多保存 32 MiB 编码结果和 128 条决定，--cache-mib 取值 0–128，0 表示关闭。缓存不落盘。总进程内存包括解码像素、JSON 和网络缓冲，会超过缓存容量。并发大包变换串行执行，流式回答不占变换槽。
- 默认 HTTP 路径支持 POST /v1/responses、/v1/responses/compact 与 GET 或 HEAD /v1/models，支持普通、gzip、Zstd 请求和 SSE 响应。默认不处理未知端点、浏览器 Origin、WebSocket 升级和签名请求。编码与解码后的单个请求各有 96 MiB 本地处理上限。超大请求可能被本地或上游拒绝。无应用层自动重试。

## 源码

Go 1.27.4 或更新版本。make build 生成 bin/imagebudget，make test 验证模块、静态检查及竞态，make dist 在 dist 下构建四个目标和 SHA256SUMS。构建使用 Go、make 和 shasum，集成测试另用 Python 3。运行发行二进制无需这些工具。项目采用 [MIT 许可证](../LICENSE)。[第三方声明](../THIRD_PARTY_NOTICES.txt)随源码提供。
