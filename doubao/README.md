# 豆包技能

[全部平台](../README.md) · [导入流程](#导入流程) · [技能规则](../codex-relay/SKILL.md) · [开发指南](../codex-relay/README.md#开发指南)

## 技能目录

| 技能 | 用途 | 运行环境 | 使用说明 |
| --- | --- | --- | --- |
| [Codex Relay](../codex-relay/) | 用文字或语音管理 Codex 会话、补充要求、排队和查收回复 | 本地电脑，已登录 Codex CLI | [快速安装](#快速安装) · [首次验证](#首次验证) · [常见问题](#常见问题) |

## 导入流程

1. **选择方式**　先查看技能的安装指南。Codex Relay 推荐[本地直装](#快速安装)，安装后直接跳到第 3 步。
2. **上传技能**　仅使用个人版时，在豆包工作选择「插件 · 技能」→「添加」→「上传技能」→「选择文件」，上传该技能的 ZIP，等待安全检测完成。
3. **核对开关**　在「插件 · 技能」→「管理」→「技能」中检查来源。直装版在「本地」，上传版在「个人」，同名技能只启用一份。
4. **验证使用**　新建工作任务，按技能要求选择运行环境并执行首次验证。Codex Relay 两种安装方式都选「本地电脑」。

## 快速安装

- **本地直装**　推荐在运行豆包工作的电脑上安装。豆包从 `~/.agents/skills/codex-relay/` 发现技能，直接使用随包程序，无需上传 ZIP。
- **其他方式**　已有安装包可[离线安装](#发布安装)。需要「个人」技能时选[上传安装](#导入技能)。从源码构建请看[开发指南](../codex-relay/README.md#开发指南)。

### 运行条件

- **选择电脑**　在能运行豆包工作「本地电脑」任务的机器上操作。提供 macOS 和 Linux 的 ARM64、x86-64 安装包，暂未提供 Windows 原生程序。
- **准备工具**　预编译版无需 Go、Node.js 或 npm。安装命令用到 `curl`、`unzip`、`awk`、`cmp`，以及 `shasum` 或 `sha256sum`。若用 npm 安装 Codex CLI，仍需保留 Node.js。
- **安装依赖**　已有 Codex CLI 可跳过。Mac 安装了 Homebrew 时运行 `brew install --cask codex`。其他环境可按 [Codex 官方安装指南](https://github.com/openai/codex#installing-and-running-codex-cli) 安装。
- **核实登录**　在终端运行以下两条命令。若未登录，运行 [`codex login`](https://developers.openai.com/codex/cli/reference/#codex-login) 完成授权，再检查登录状态。本文用 Codex CLI `0.179.0` 验证。

  ```sh
  codex --version
  codex login status
  ```

### 安装程序

- **源码安装**　在仓库根目录执行 `make -C codex-relay/scripts install-douban`，构建条件见[开发指南](../codex-relay/README.md#开发指南)。

- **发布安装**　在终端执行下列命令。[安装脚本](../codex-relay/scripts/install.sh)会选择平台，下载 ZIP 和 SHA256SUMS，校验并试运行程序，成功后再安装技能。

  ```sh
  (set -e; file=$(mktemp); trap 'rm -f "$file"' EXIT; curl -fsSL --retry 3 https://raw.githubusercontent.com/zhengyuhong/skills/master/codex-relay/scripts/install.sh -o "$file"; sh "$file")
  ```

- **已有仓库**　如果已经下载本仓库，在仓库根目录运行 `sh codex-relay/scripts/install.sh` 即可，以上两种命令任选一种。
- **核对结果**　确认 ZIP 校验通过，输出显示「本地技能已安装」或「已是相同版本」。直装目录应包含以下两个文件。

  ```text
  ~/.agents/skills/codex-relay/
  ├── SKILL.md
  └── scripts/codex-relay
  ```

### 启用技能

1. **查看技能**　在豆包工作打开「插件 · 技能」→「管理」→「技能」，检查「本地」分组的 Codex Relay。在 macOS Apple Silicon 实测可自动发现并启用，无需重启。
2. **排除重名**　只开启刚安装的本地版。若已上传个人版，关闭「个人」下的同名开关。若「本地」也有多份，按[常见问题](#常见问题)核对来源。
3. **新建任务**　选择「本地电脑」，在「技能」中选择 Codex Relay，按下方口令验证。手机发起任务时保持这台电脑在线。

## 首次验证

- **连接检查**　在终端执行下列命令。返回的 JSON 应包含 `projects` 和 `sessions`，列表可为空。个人上传版将程序路径换成 `"$HOME/.local/bin/codex-relay"`。输出可能带有私有项目名和路径，请勿公开粘贴。

  ```sh
  "$HOME/.agents/skills/codex-relay/scripts/codex-relay" thread list
  ```

- **技能检查**　在豆包新任务中发送下面这句话，当前源码有 25 个业务命令和 4 个只读 RPC，旧版安装包可能只有 24 个业务命令。

  > 使用当前选中的 Codex Relay，在本地电脑执行 capabilities 和 thread list。只报告是否使用技能自带程序、版本、业务命令数、只读 RPC 数和项目数量。隐藏路径和标识，不发送指令。

- **消息检查**　选择允许测试的项目，按顺序逐条发送，把「示例项目」替换成目录中的完整项目名。测试会新建会话并调用一次模型。若已有「直装验证」会话，请换用唯一标题。若目录为空，先在 Codex 打开一个本地项目再刷新。

  | 步骤 | 发给豆包的话 | 预期结果 |
  | --- | --- | --- |
  | 选择项目 | 有哪些项目？ | 返回带编号的项目列表 |
  | 新建会话 | 请按 thread list 核对项目「示例项目」，仅在该项目新建会话「直装验证」并进入它。有歧义先问我。 | 确认项目和会话名 |
  | 实际投递 | 发送指令，仅回复 RELAY_OK，不调用任何工具 | 只发一次，自动等到本次最终回复 |
  | 核实回执 | 查看刚才的投递状态和回复原文 | 同一条投递已完成，原文为 `RELAY_OK` |

- **判断成功**　需同时确认原回执显示 `completed` 和回复原文为 `RELAY_OK`。若只看到测试字符串，先查回执。没有回执时不能判定成功。
- **避免重发**　普通发送超时后自动按原回执继续等。客户端中断后先核对原任务，避免重复发送。

## 语音操作

| 目的 | 示例口令 | 行为 |
| --- | --- | --- |
| 浏览项目 | 有哪些项目？ | 返回项目编号，编号仅在本次对话有效 |
| 新建会话 | 在第一个项目新建会话，叫本周排查 | 多个根目录时先选择目录 |
| 切换会话 | 进入一点二 | 进入当前编号中第一个项目的第二个会话 |
| 发送指令 | 发送指令，检查当前项目的测试结果 | 只发一次，自动等待最终回复 |
| 只发不等 | 只发不等，发送指令，检查当前项目的测试结果 | 投递后立即报告状态 |
| 查询进展 | 现在进行到哪了？ | 返回当前进度及近期过程说明 |
| 等待更新 | 有新进展就告诉我 | 等一次新事件，最长 60 秒，结束后不会主动推送 |
| 查询摘要 | 有公开推理摘要吗？ | 仅在模型提供时返回摘要 |
| 实时补充 | 补充指令，只检查最近七天的数据 | 追加到仍在执行的原轮次，共享最终回复 |
| 独立排队 | 排队指令，再检查磁盘空间 | 后续独立执行，不保证上一项已成功 |
| 查看队列 | 查看任务队列 | 返回执行数和排队数 |
| 追踪任务 | 继续等最初的任务 | 按原回执等待，不受后续排队影响 |
| 查收回复 | 有回复吗？ | 每批至多五条，过程事件不占未读 |
| 继续朗读 | 继续读 | 按上次停下的位置续读 |
| 确认操作 | 有什么待确认的？ | 核实范围后另说「确认」或「取消」，修改后重新确认 |
| 确认已读 | 收到 | 只确认刚播完的批次，不批准操作 |
| 留在豆包 | 豆包豆包，解释一下刚才的结果 | 只在豆包内处理 |

- **权限边界**　指令可触发本机 Codex 读写文件或运行命令。核对目标和范围后再确认，语音确认不能代替系统审批。不要将密钥发给豆包。
- **手机接入**　从手机使用时，保持电脑在线并确认豆包可连接到这台电脑。先在桌面完成验证。

## 发布安装

- **选择附件**　已通过自动安装命令完成安装的用户可跳过本节。手动安装时运行 `uname -sm`，下载对应 ZIP 和同一批 [SHA256SUMS](https://github.com/zhengyuhong/skills/releases/download/v1.0.0/SHA256SUMS)，放在同一目录并保留原文件名。
- **区分文件**　GitHub 自动生成的 `Source code (zip)` 是整个仓库的源码，豆包需要下表中的平台 ZIP。

| 电脑 | `uname -sm` | 下载文件 |
| --- | --- | --- |
| Mac · Apple Silicon | `Darwin arm64` | [codex-relay-darwin-arm64.zip](https://github.com/zhengyuhong/skills/releases/download/v1.0.0/codex-relay-darwin-arm64.zip) |
| Mac · Intel | `Darwin x86_64` | [codex-relay-darwin-amd64.zip](https://github.com/zhengyuhong/skills/releases/download/v1.0.0/codex-relay-darwin-amd64.zip) |
| Linux · ARM64 | `Linux aarch64` | [codex-relay-linux-arm64.zip](https://github.com/zhengyuhong/skills/releases/download/v1.0.0/codex-relay-linux-arm64.zip) |
| Linux · x86-64 | `Linux x86_64` | [codex-relay-linux-amd64.zip](https://github.com/zhengyuhong/skills/releases/download/v1.0.0/codex-relay-linux-amd64.zip) |

- **离线安装**　将[安装脚本](../codex-relay/scripts/install.sh)另存为 `install.sh`，与 ZIP 和校验清单放在同一目录。进入该目录执行以下命令，再按[启用技能](#启用技能)检查。该步骤无需联网，使用 Codex 时仍需登录。

  ```sh
  sh install.sh --from .
  ```

- **项目安装**　如只需项目内可用，将校验过的 ZIP 解压至该项目的 `.agents/skills/codex-relay/`，保留 `SKILL.md` 和可执行的 `scripts/codex-relay`。避免与全局直装版同时启用。

### 导入技能

- **准备文件**　仅需个人版时，下载[安装脚本](../codex-relay/scripts/install.sh)，在脚本所在目录执行以下命令。已有同目录 ZIP 和校验清单时可加 `--from .`。

  ```sh
  sh install.sh --personal
  ```

- **备用程序**　此模式将备用程序安装到 `~/.local/bin/codex-relay`，并打印待上传 ZIP 的路径。macOS 上传后附件可能缺少执行权限，请保留备用程序。
- **上传技能**　在豆包工作打开「插件 · 技能」→「添加」→「上传技能」→「选择文件」，选择刚才打印的 ZIP。Mac 可按 `⌘⇧G` 粘贴完整路径。
- **确认上传**　仅在更新已有技能时选择「上传并替换」。安全检测完成后，到「管理」→「技能」开启「个人」版，关闭「本地」下的同名技能。
- **验证使用**　新建「本地电脑」任务，加载个人技能 `codex-relay`，执行[首次验证](#首次验证)。

## 常见问题

| 现象 | 处理方法 |
| --- | --- |
| 找不到 `codex` 或无法连接 App Server | 在豆包本地终端检查 `command -v codex` 和 `codex --version`，确认豆包和终端使用同一用户及正确的 PATH，安装后重启豆包 |
| 提示未登录 | 用同一系统用户运行 `codex login`，再执行 `codex login status` |
| ZIP 校验失败 | 停止安装，重新下载同一 Release 的 ZIP 和校验清单 |
| 上传后提示无法执行 | macOS 导入附件可能丢失执行权限，确认 `"$HOME/.local/bin/codex-relay" capabilities` 可用，缺少时重新执行 `sh install.sh --personal` |
| macOS 阻止运行 | 核实来源与校验值，或从审阅过的源码本机构建 |
| 找不到直装技能 | 核对 `~/.agents/skills/codex-relay/SKILL.md` 是否存在，避免多套一层目录。重新打开技能管理页，在「本地」启用，再新建「本地电脑」任务 |
| 出现多个 Codex Relay | 仅启用目标副本。可在安装前先关闭同名旧条目。无法区分时逐个启用，在新任务请豆包检查实际程序是否为 `~/.agents/skills/codex-relay/scripts/codex-relay` |
| 豆包直接回复了验证词 | 在 Codex 检查目标会话，再请豆包按原回执查收。仅在确认从未投递后，才按[实际投递口令](#首次验证)发送 |
| 版本正确却缺少新命令 | 按[更新卸载](#更新卸载)更新当前启用的副本，按[首次验证](#首次验证)在新任务核对命令列表 |
| 目录为空或项目标签不可用 | 核实 Codex 账户与项目，若 `labels_unavailable` 为真，先检查 CLI 对项目接口的支持 |
| 当前任务不能补充 | 只支持由本中继持有的活跃轮次，原任务已结束时另发新任务 |
| 超时或状态未核实 | 按原回执查进度，超时只表示本次等待结束，勿自动重发 |

## 更新卸载

- **更新准备**　先查完运行中的任务，备份[本机状态](../codex-relay/README.md#状态迁移)。更新或卸载技能均保留 Codex 会话和中继回执数据库。
- **更新直装**　重跑[安装程序](#安装程序)。内容相同则跳过，发生变更时旧目录保存在 `~/.agents/relay-backup.XXXXXXXX/` 下。新建任务执行[首次验证](#首次验证)。
- **移除直装**　关闭「本地」下的对应开关，将 `~/.agents/skills/codex-relay/` 移出技能目录。项目版仅移走对应项目下的同名目录。
- **更新个人**　按[导入技能](#导入技能)重新安装备用程序并替换上传的 ZIP。
- **移除个人**　在「个人」分组删除对应技能。确认没有其他副本依赖备用程序后，可运行 `rm -i "$HOME/.local/bin/codex-relay"`。
