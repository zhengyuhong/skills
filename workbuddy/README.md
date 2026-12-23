# WorkBuddy · Codex Relay

[全部平台](../README.md) · [技能规则](../codex-relay/SKILL.md) · [共用源码](../codex-relay/scripts/)

## 技能目录

- **管理会话**　用 [Codex Relay](../codex-relay/) 浏览本机 Codex 项目、转发任务和查收回复。
- **独立安装**　WorkBuddy 使用独立的技能目录，可与豆包同时安装。

## 快速安装

- **准备环境**　在使用 WorkBuddy 的电脑上安装 Go 1.26.4、Make 和 Codex CLI，用 `codex login status` 确认已登录。
- **本地安装**　在仓库根目录运行以下命令，只更新当前用户的 WorkBuddy 技能。

  ```sh
  make -C codex-relay/scripts install-workbuddy
  ```

- **核对文件**　安装目录 `~/.workbuddy/skills/codex-relay/` 包含独立的 `SKILL.md` 和可执行的 `scripts/codex-relay`，安装后可脱离仓库运行。
- **离线安装**　使用 `make -C codex-relay/scripts release` 构建的平台 ZIP 和同批 `SHA256SUMS`，按需替换下面的安装包目录。

  ```sh
  sh codex-relay/scripts/install.sh --workbuddy --from codex-relay/scripts/dist
  ```

## 首次验证

- **检查连接**　在 WorkBuddy 新建任务，选择 `codex-relay`，输入下面的只读请求。

  > 用 Codex Relay 列出所有项目和各自的会话数，不发送指令。

- **核对结果**　在终端运行以下命令，核对项目数、会话总数和零会话项目。

  ```sh
  "$HOME/.workbuddy/skills/codex-relay/scripts/codex-relay" capabilities
  "$HOME/.workbuddy/skills/codex-relay/scripts/codex-relay" thread list --view projects
  ```

- **排查版本**　新旧包可能同为 `1.0.0`，请检查 `capabilities` 返回的 `status_timeout_seconds` 是否为 480，缺失时从源码安装。
- **排查连接**　若无法连接，在 WorkBuddy 的本地终端核对 `command -v codex` 和 `codex login status`，确认使用同一系统用户与 Codex 账户。

## 常用口令

| 操作 | 输入示例 | 预期结果 |
| --- | --- | --- |
| 列出会话 | 列出项目和会话 | 按项目编号展示会话标题 |
| 进入会话 | 进入 1.2 | 核对第一个项目的第二个会话并回放近期记录 |
| 发送任务 | 发送指令，检查当前项目的测试结果 | 只发一次，按原回执自动等到最终回复 |
| 验证等待 | 发送指令，执行 sleep 600，结束后只回复 TEST_10MIN_OK | 约十分钟后收到本次回复，无需催问 |
| 只发不等 | 只发不等，发送指令，检查当前项目的测试结果 | 投递后立即报告状态 |
| 补充要求 | 补充指令，只看最近七天 | 追加到正在执行的轮次 |
| 独立排队 | 排队指令，再检查磁盘空间 | 为下一项任务保留独立回执 |
| 查看进展 | 继续看 | 从当前会话的上次位置追加新事件 |
| 查收回复 | 有回复吗 | 摘要展示未读回复，可说“读原文” |
| 本地解释 | 只在本地，解释刚才的结果 | 留在 WorkBuddy，不调用中继 |

## 两端共用

- **等待边界**　单次超时会自动续等，任务中断、需确认或 WorkBuddy 停止运行时结束。重新进入后查原任务，避免重发。
- **切换平台**　两端共用本机 Codex 会话、回执和已读位置，新对话需要重新列出会话并核实目标。
- **核实待办**　两端也共用待确认事项，另一端已处理或令牌失效时重新查询，避免重复投递。
- **更新技能**　重复安装会跳过相同内容，更新时旧版备份到 `~/.workbuddy/relay-backup.XXXXXXXX/`。
- **卸载技能**　将 `codex-relay` 移出 WorkBuddy 的技能目录，保留[共享状态](../codex-relay/README.md#状态迁移)。
