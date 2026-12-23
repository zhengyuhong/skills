# Codex Relay

[全部平台](../README.md) · [豆包指南](../doubao/README.md) · [WorkBuddy 指南](../workbuddy/README.md)

## 目录结构

- **共用程序**　[scripts/](scripts/) 维护 Go 程序、构建规则、安装脚本和测试。
- **共用规则**　[SKILL.md](SKILL.md) 统一定义两端的指令、正文传递、摘要朗读与原文续读方式，每个 ZIP 仅包含它和 `scripts/codex-relay`。
- **回复方式**　文字模式默认分批展示会话。朗读模式和查收未读先给短摘要，要求“读原文”“继续读”或“完整展示”时展开。客户端负责播放，生成摘要不会自动标记已读。
- **共享状态**　同一系统用户和 Codex 账户共用回执、已读位置及待确认事项。在另一端处理过同一批次后，如令牌失效，重新查询再操作。

## 命令示例

- **选择程序**　以下示例使用豆包直装路径。WorkBuddy 用户将 `RELAY` 设为 `"$HOME/.workbuddy/skills/codex-relay/scripts/codex-relay"`。

- **查看能力**　`capabilities` 在本地返回命令、参数、标准输入约定和只读 RPC 清单。

  ```sh
  RELAY="$HOME/.agents/skills/codex-relay/scripts/codex-relay"
  "$RELAY" capabilities
  "$RELAY" thread list
  "$RELAY" rpc project/list
  ```

- **项目统计**　`"$RELAY" thread list --view projects` 返回项目编号、ID、名称、根目录数及会话数，保留空项目，不返回路径和会话标题。未分组会话计入总数并单列统计。默认 `thread list` 仍返回完整目录。

- **创建会话**　将 PID 设为选中的项目 ID，多根项目加 `--root N`，从 1 开始编号。

  ```sh
  printf '%s\n' '本周排查' | "$RELAY" thread create --project-id "$PID"
  ```

- **发送消息**　将 TID 设为会话 ID，核对标题与项目后再发送，标题和消息仅走标准输入。

  ```sh
  "$RELAY" thread enter --thread-id "$TID"
  printf '%s\n' '仅回复测试成功，不调用工具。' | "$RELAY" message send --thread-id "$TID" --wait-seconds 3
  "$RELAY" message status --thread-id "$TID"
  ```

- **查询队列**　执行 `"$RELAY" message pending --thread-id "$TID"`，核实 active_turn_id 和 active_message_id 对应原任务后将轮次 ID 赋给 TURN。
- **补充要求**　只追加尚未完成的要求，已发生的操作无法撤销，轮次变化或连接不属于中继时停止。

  ```sh
  printf '%s\n' '只统计 CPU 节点' | "$RELAY" message steer --thread-id "$TID" --turn-id "$TURN"
  ```

- **独立排队**　排队顺序不保证前一任务成功，需要成功依赖时先核实前一任务结果。

  ```sh
  printf '%s\n' '再检查磁盘空间' | "$RELAY" message queue --thread-id "$TID"
  ```

- **指定查收**　MID 取自原投递的 message_id，省略时优先选择当前活跃的中继任务，否则使用会话保留的回执。

  ```sh
  "$RELAY" message status --thread-id "$TID" --message-id "$MID"
  "$RELAY" message status --thread-id "$TID" --message-id "$MID" --wait-seconds 480
  ```

- **风险暂存**　`decision prepare` 支持 `--mode queue` 或 `--mode steer --turn-id "$TURN"`，批准时沿用原方式并重新核对轮次与队列。
- **只读查询**　`rpc` 限定为 `project/list`、`thread/list`、`thread/read`、`thread/queue/list`，过滤字段以 `capabilities` 为准。

## 会话回放

- **进入会话**　`thread enter` 返回 timeline，直接按顺序展示请求、公开推理摘要、进度、计划、操作状态和最终回复。即使没有中继回执，也能查看 Codex 已保存的会话记录。
- **读取历史**　`thread timeline` 独立读取会话，最多返回三轮、十六段、八千字。长文本每两千字分段，continuation 表示续接上一段。操作只显示类别和状态，无公开摘要时不显示推理内容。
- **翻页刷新**　FIRST 取自最早一页的 first，CURSOR 取自最新一页的 cursor。向前阅读只更新 FIRST，刷新只更新 CURSOR，more 表示当前方向还有记录。游标失效后重新取近期页。两者均与消息进度、已读和审批分开。

  ```sh
  "$RELAY" thread timeline --thread-id "$TID"
  "$RELAY" thread timeline --thread-id "$TID" --before "$FIRST"
  "$RELAY" thread timeline --thread-id "$TID" --since "$CURSOR" --wait-seconds 15
  ```

- **跟进事件**　加 `--since` 后可选等待 0 到 60 秒，默认立即返回。运行中的会话出现新事件或结束时返回，等待超时保留游标。记录来自 Codex 的会话快照，未落入快照的实时进展可按原回执查询。
- **展示边界**　仅浏览时间线时每次最多自动跟进四批，每批最多等 15 秒。说“继续看”接着读取，说“往前翻”回看历史。支持分段回复时逐批显示，其余情况合并展示。宿主结束本次对话调用后无法继续主动推送。

## 过程事件

- **查询进展**　沿用原消息回执，`progress` 取最新事件，`events` 取最近十条，`reasoning` 只取模型公开提供的最新推理摘要。

  ```sh
  "$RELAY" message progress --thread-id "$TID" --message-id "$MID"
  "$RELAY" message events --thread-id "$TID" --message-id "$MID"
  "$RELAY" message reasoning --thread-id "$TID" --message-id "$MID"
  ```

- **等待更新**　把上次查询同一任务返回的 cursor 赋给 CURSOR，三个命令均可加 `--after` 和 `--wait-seconds`，等待时间默认为 0，取值 0 至 60 秒。

  ```sh
  "$RELAY" message events --thread-id "$TID" --message-id "$MID" --after "$CURSOR" --wait-seconds 60
  ```

- **读取游标**　事件按序号递增，`events --after 0` 从保留的最早一条开始，每页最多十条，more 为真时用返回的 cursor 翻页。进度、摘要和事件分别记录游标。
- **识别状态**　status 为 updated 时有事件，no_update 时暂无更新，timeout 时本次等待结束，finished 时没有更多事件且投递已结束。progress 表示投递状态，最终回复仍用 `message status` 或 `message unread` 查收。
- **采集范围**　中继写连接记录任务开始、过程说明、计划、操作状态及公开推理摘要，外部连接、旧会话或断连期间可能缺少事件。模型未提供摘要时返回空列表。
- **存储限制**　同一账户库的 progress_events 表每个会话最多保留 200 条，每条正文最多 800 字，按轮次隔离，独立于未读与审批。原始推理、工具参数、终端输出和代码差异不进入该表。
- **隐私保护**　常见密钥、网址与本机路径会被过滤，文字仍可能包含项目内容，请保护本地数据库。等待只持续到本次调用返回，不提供后台主动推送。

## 运行机制

- **目录核验**　`thread list`、`project list` 和 `rpc project/list` 统一按创建时间、项目 ID 排序。同一连接完成空会话创建、命名和回读，首条消息已匹配回执但目录尚未更新时只重查目录。
- **投递回执**　每条投递先登记独立消息 ID，普通任务忙时排队，两分钟内按会话、模式、目标和正文去重，未核实的投递不自动重试。
- **后台等待**　每个本机活跃会话通过私有 Unix 套接字复用一个写进程，队列清空且轮次结束后空闲数秒退出。
- **默认等待**　豆包和 WorkBuddy 的普通发送只投递一次，先等 3 秒。返回 `continue_wait: true` 时，技能按原回执循环调用下方命令，直到收到匹配的最终回复。单次超时和浏览批次上限不结束查收。

  ```sh
  "$RELAY" message status --thread-id "$TID" --message-id "$MID" --wait-seconds 480
  ```

- **等待时间**　CLI 单次发送默认等 60 秒，可指定 0 至 60 秒。状态查询默认立即返回，指定原回执后可等 0 至 480 秒。中继在一次调用中持续检查，有结果立即返回。技能不限制续等次数。需要立即返回时说“只发不等，发送指令，检查测试结果”。明确补充或排队也立即返回。
- **计时口径**　等待取得最终回执时，`elapsed_since_send_ms` 记录从本地登记投递到本次查收的毫秒数，含排队及调用间隔。首次发送等待计一次，每次续等各计一次，立即查询不计。
- **停止条件**　任务结束、队列暂停、回执未核实、需要用户决定或宿主中止时停止等待。自动查收不会恢复中断队列、代办审批或标记已读。
- **共享结果**　补充通过 `turn/steer` 绑定原轮次，独立投递使用 `thread/queue/add`，按轮次查收未读，补充不重复计数。
- **外部连接**　其他应用持有的活跃轮次可追加原生排队任务，无法实时补充时明确拒绝。
- **中断处理**　关机、断网或宿主强制结束后台进程可能中断任务，先查原回执，原轮次中断后明确使用 `message wait` 等待对应队首任务时，可按原队列 ID 恢复执行，不重复入队。
- **审批边界**　确认绑定会话、最新轮次和队列，三十分钟有效，技能确认不代答系统审批。

## 状态迁移

- **升级准备**　先核对旧版未决投递，停止旧版后备份账户目录，升级时保留原数据库和回执。
- **本机状态**　新账户使用 `~/.local/share/codex-relay/<账户摘要>/relay.sqlite`，数据含待确认正文，禁止分享或提交。
- **旧库复用**　已有 `~/.local/share/codex-remote/<账户摘要>/` 时继续使用其中的 `remote.sqlite`，沿用 `records(id,data,rev)`。
- **回执迁移**　首次访问旧回执时将其导入同库的 `deliveries` 表，保留旧表中的已读位置与确认事项，新表仅存任务标识、状态、摘要及时间。
- **文件迁移**　首次访问时按需导入旧 JSON、空会话记录、回执和已读位置，保留源文件，旧文件的确认与已读令牌失效。
- **确认复核**　SQLite 待确认事项仍须通过内容、时间与会话校验，出现 `review_required` 时重新核实。

## 开发指南

- **构建条件**　从源码安装需 Git、Go 1.26.4、Make、zip、unzip 和 shasum。首次构建需下载 Go 模块。
- **进入目录**　在仓库根目录运行 `cd codex-relay/scripts`，以下命令均在该目录执行。

| 安装方式 | 构建命令 | 安装位置 |
| --- | --- | --- |
| 豆包直装 | `make install-douban` | `~/.agents/skills/codex-relay/` |
| 豆包上传 | `make install-personal` | 备用程序在 `~/.local/bin/codex-relay`，按提示上传 ZIP |
| WorkBuddy 直装 | `make install-workbuddy` | `~/.workbuddy/skills/codex-relay/` |

### 开发验证

- **构建程序**　`make build` 生成本机程序，`make package` 在 `dist/` 生成两端共用的本机 ZIP。
- **执行测试**　`make test` 执行静态检查、单元测试和离线安装测试，`make integration` 校验 Codex CLI 协议及共用 ZIP 的内容和执行权限，并测试两种输入方式、跨端回执和已读位置。
- **集成验证**　集成测试使用临时 HOME 和 CODEX_HOME、真实 App Server 与本地 HTTP 模型，覆盖目录核验、去重、并发确认、已有写连接、过程增量查收和最终未读隔离。
- **验证超时**　`RELAY_LONG_TEST=1 make integration` 使用延迟 66 秒的响应，验证短等待超时后可补充和排队、长等待能跨过 60 秒取得结果，原任务只有一份回执。
- **发布打包**　`make release` 为 macOS 和 Linux 的 ARM64、x86-64 构建四个 `codex-relay-<系统>-<架构>.zip` 并校验 `dist/SHA256SUMS`。同一份安装包默认安装到豆包，添加 `--workbuddy` 切换到 WorkBuddy。
- **维护代码**　协议客户端位于 `internal/appserver/`，业务和命令表位于 `internal/relay/`，状态及迁移逻辑位于 `internal/store/`。
