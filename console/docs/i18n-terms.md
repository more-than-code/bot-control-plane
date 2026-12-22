# Words and rules for the Chinese console

The one Chinese word for each product term, and how Chinese text is written in the console (spec
`docs/spec-console-i18n.md` §4.4). Every text in `src/lib/i18n/zh-CN/` follows it. A new term is added here first.

## Terms

| English | Chinese | English | Chinese |
|---|---|---|---|
| host | 主机 | deploy | 部署 |
| project | 项目 | roll back | 回滚 |
| organization | 组织 | service | 服务 |
| catalog | 目录 | container | 容器 |
| catalog entry | 目录条目 | program | 程序 |
| member | 成员 | process | 进程 |
| owner | 所有者 | env set | 环境变量集 |
| admin | 管理员 | secret | 密钥 |
| access | 访问权限 | join token | 加入令牌 |
| access level: metrics | 监控 | host policy | 主机策略 |
| access level: deploy | 部署 | health check | 健康检查 |
| problem | 问题 | passkey | 通行密钥 |
| alert | 告警 | public address | 公开地址 |
| notification | 通知 | connected app | 已连接的应用 |
| upgrade (the agent) | 升级 | sign in, sign out | 登录、退出登录 |

| State | Chinese | State | Chinese |
|---|---|---|---|
| online | 在线 | succeeded | 成功 |
| offline | 离线 | failed | 失败 |
| asleep | 休眠 | rolled back | 已回滚 |
| up | 正常 | stopped | 已停止 |
| down | 异常 | revoked | 已撤销 |

| Button | Chinese | Button | Chinese |
|---|---|---|---|
| Save | 保存 | Create, New | 创建、新建 |
| Cancel | 取消 | Remove | 移除 |
| Delete | 删除 | Refresh | 刷新 |

## Not translated

- Product and tool names: Deploybot, bot-agent, GitHub, Google, Docker, systemd, MCP, API. The host's agent is "agent".
- Commands, file names and config keys (`runner.toml`, `agent_upgrade`), and anything in `<code>`.
- What a person typed (host, project and entry names), log lines, the changelog on What's new, and the API's own messages.

## Writing

- Full-width punctuation in a Chinese sentence: ，。：；？！（）“”. No 【】.
- A space between Chinese and Latin letters or numbers: "升级到 0.2.30", "5 分钟前". None beside full-width punctuation.
- Address the person as 你, not 您. A button is a verb with no full stop; a sentence ends with 。
- A confirmation asks: "要移除……吗？"
- A sentence with a value keeps its `{name}`; move it to where Chinese wants it.
- A count needs only the `_other` key. Chinese has one form.
