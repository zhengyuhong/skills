# Skills

## 技能目录

- **共用技能**　[Codex Relay](codex-relay/) 通过豆包和 WorkBuddy 管理本机 Codex 项目、会话、任务和回复。
- **共用状态**　同一系统用户和 Codex 账户下，两端共用会话、回执、已读位置和待确认事项。

## 本地安装

| 平台 | 在仓库根目录执行 | 使用说明 |
| --- | --- | --- |
| [豆包](doubao/) | `make -C codex-relay/scripts install-douban` | [安装指南](doubao/README.md#快速安装) · [首次验证](doubao/README.md#首次验证) |
| [WorkBuddy](workbuddy/) | `make -C codex-relay/scripts install-workbuddy` | [安装指南](workbuddy/README.md#快速安装) · [首次验证](workbuddy/README.md#首次验证) |

- **同时安装**　在仓库根目录执行 `make -C codex-relay/scripts install-douban install-workbuddy`。
- **开发验证**　[开发指南](codex-relay/README.md#开发指南)列出构建依赖、测试命令和打包方式。
