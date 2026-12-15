# ImageBudget 0.2.0-rc.1 验证记录

## 初版验证范围

- macOS arm64 和 Linux amd64 上运行 go test -race ./... 和 go vet ./...，共 12 个顶层测试，另有表格子用例。覆盖图像保护、质量拒绝、缓存字节和条数淘汰、相同前缀、并发重放、gzip 与 Zstd、SSE 首段、上游状态码、修改冲突及配置恢复。Mac 额外运行 go mod verify。
- 用最终构建在 Mac 图形用户 launchd 和 Linux systemd 用户环境中安装、检查、请求、停用、替换二进制、再次启用、卸载。验证配置文件逐字节恢复。Linux 无 systemd 容器另测 external 绑定与还原。所有测试使用隔离目录和回环模拟上游。升级动作使用同版二进制演练，未验证未来版本的跨版本迁移。
- macOS 的 CLI 0.177.4、VS Code 扩展内置 0.178.0-alpha.5、桌面端内置 0.177.4 的 app-server 均通过 tests/runtime.py。三者在模拟上游依次收到 41,076、567,685 和 567,912 字节，工具图被转换为 JPEG，第二轮纯文字后历史图片 SHA-256 不变。另一个 1600×1000 合成图样本的后续请求从 3,664,338 降至 851,091 字节。两组样本不同。
- 四个平台构建成功。Mac Intel 与 Linux arm64 没有原生运行验证。

## 私有图片样本

仅本机提取旧会话 14 个输出中的 18 张工具图，添加模拟后续文字，未发送到外网，也没有包含在源码中。不是完整会话请求。

| 模式 | 字节 | 变化 |
|---|---:|---|
| 原始、默认保护 | 58,460,406 | 所有图均标 original，保持原样 |
| --include-original | 12,496,632 | 10 张 PNG 转为 JPEG，8 张 JPEG 原样保留 |

体积下降约 78.6%。全部图片保持原尺寸。独立解码比较，10 张重编码图的 RGB PSNR 在 38.64–47.30 dB。相同样本连续 5 次核心处理输出逐字节一致。重放测试的本机 10 张 PNG 均命中。

Mac Apple M4 回环 HTTP 模拟上游中，短文字直连中位 0.24 ms，经服务 0.29 ms，各测 61 次排除首次。大图样本 7 次请求，首次 2015 ms，其后中位 402 ms，6 次重放共 60 次本机图片命中。结果随硬件与负载变化，未包含远端模型推理。

## 后续 WebSocket 对照

在一次额外的合成判色测试中，CLI、编辑器与桌面应用的内置运行时通过前台 WebSocket 适配器完成了看图和文字追问。CLI 经本地网关发送的追问请求正文，HTTP 全量重放为 591,243 字节，WebSocket 增量续接为 2,100 字节。两次追问的缓存输入占比均约 99.6%。网关到模型提供方仍走 HTTP，不能从本地数据推算外网流量、费用或普遍的缓存命中率。

这些测试没有实际操作 GUI，也没有验证复杂视觉任务的准确率、客户端自动更新或长时间运行。字节稳定只是复用前缀的必要条件之一。启动新策略时旧请求中原图的首次变化仍可能造成缓存失配。[OpenAI 提示缓存说明](https://developers.openai.com/api/docs/guides/prompt-caching)。

生产试点应对新建独立会话使用相同提供方、模型、传输和工具设置，分别测直连和优化。预热后比较 usage.input_tokens_details.cached_tokens 与输入 token 的比例、首字延迟、413 和实际小字或细节判断。若中转不返回这些字段，标记为不可测。不要把 status 的 local_hits 当作 API 命中。若接入后精度或命中率明显下降，可 disable 恢复直连。

## 可复现测试

在源码目录执行。真实服务测试使用临时 HOME 与 CODEX_HOME，在当前用户的服务管理器中注册临时单元，完成后卸载。无 systemd 的环境只运行 external 版本。运行时测试只针对指定二进制启动的 app-server，模拟端点会请求 view_image 读取本轮合成图。

```sh
make test
make build
go test -run '^$' -bench Hot .
python3 tests/lifecycle.py bin/imagebudget
python3 tests/lifecycle.py bin/imagebudget --external
python3 tests/runtime.py bin/imagebudget "$(command -v codex)"
uv run tests/runtime_ws.py bin/imagebudget "$(command -v codex)"
```
