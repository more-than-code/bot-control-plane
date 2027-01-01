# Words and rules for the Chinese console

The one Chinese word for each product term in each language, and how Chinese text is written in the console (spec
`docs/spec-console-i18n.md` §4.4). Every text in `src/lib/i18n/zh-CN/` and `zh-TW/` follows it. A new term is added
here first. Traditional is written in Taiwan's words, not converted from Simplified.

## Terms

| English | Simplified (`zh-CN`) | Traditional (`zh-TW`) |
|---|---|---|
| host | 主机 | 主機 |
| Assistant (every AI chat of ours: in the console, in the demo, on deploybot.dev) | 助手 | 助理 |
| chat (with the assistant) | 对话 | 對話 |
| project | 项目 | 專案 |
| demo (the public one) | 演示 | 示範 |
| line (of people waiting for the demo) | 排队 | 排隊 |
| broken version (in the demo) | 有问题的版本 | 有問題的版本 |
| organization | 组织 | 組織 |
| Your account (the person's own place for projects) | 你的账户 | 你的帳號 |
| You (the mark on the person's own account in the menu) | 你 | 你 |
| username (of an account) | 用户名 | 使用者名稱 |
| can view (a project open to its organization) | 可查看 | 可檢視 |
| Outside (in a project, not in its organization) | 外部 | 外部 |
| unique name (of an organization) | 唯一名称 | 唯一名稱 |
| member | 成员 | 成員 |
| Profile (the page) | 个人资料 | 個人資料 |
| picture (of a person) | 头像 | 頭像 |
| activity (what a person did) | 动态 | 動態 |
| owner | 所有者 | 擁有者 |
| admin | 管理员 | 管理員 |
| viewer | 查看者 | 檢視者 |
| catalog | 目录 | 目錄 |
| catalog entry | 目录条目 | 目錄項目 |
| service | 服务 | 服務 |
| container | 容器 | 容器 |
| image | 镜像 | 映像檔 |
| program | 程序 | 程式 |
| command | 命令 | 指令 |
| job | 任务 | 任務 |
| process | 进程 | 處理程序 |
| deploy | 部署 | 部署 |
| roll back | 回滚 | 還原 |
| digest | 摘要 | 摘要 |
| history (of deploys) | 历史记录 | 歷程記錄 |
| copy (of an entry on a host) | 副本 | 副本 |
| clone | 克隆 | 複製 |
| log | 日志 | 日誌 |
| port | 端口 | 連接埠 |
| shared network | 共享网络 | 共用網路 |
| readiness | 就绪检查 | 就緒檢查 |
| upgrade (the agent) | 升级 | 升級 |
| access | 访问权限 | 存取權限 |
| access level: metrics | 监控 | 監控 |
| access level: deploy | 部署 | 部署 |
| host policy | 主机策略 | 主機政策 |
| join token | 加入令牌 | 加入權杖 |
| enrol (a host) | 接入 | 加入 |
| approve | 批准 | 核准 |
| credential | 凭证 | 憑證 |
| registry | 镜像仓库 | 映像檔儲存庫 |
| env set | 环境变量集 | 環境變數集 |
| secret | 密钥 | 金鑰 |
| plain (value, key) | 普通 | 一般 |
| key (of an env set) | 键 | 鍵 |
| variable | 变量 | 變數 |
| placeholder (a key that needs a value) | 占位项 | 預留項 |
| reveal once, show value | 显示一次、显示值 | 顯示一次、顯示值 |
| regenerate | 重新生成 | 重新產生 |
| audit log | 审计日志 | 稽核日誌 |
| passkey | 通行密钥 | 通行金鑰 |
| problem | 问题 | 問題 |
| alert | 告警 | 警示 |
| memory | 内存 | 記憶體 |
| specs (of a host) | 配置 | 規格 |
| kernel | 内核 | 核心 |
| cloud provider | 云服务商 | 雲端供應商 |
| location (of a host) | 所在地 | 所在地 |
| processor | 处理器 | 處理器 |
| disk | 磁盘 | 磁碟 |
| mount | 挂载点 | 掛載點 |
| notification | 通知 | 通知 |
| health check | 健康检查 | 健康檢查 |
| public address | 公开地址 | 公開位址 |
| edge (of a host) | 边缘 | 邊緣 |
| web server (the edge, as a service) | 网页服务器 | 網頁伺服器 |
| built-in (a service of Deploybot's own) | 内置 | 內建 |
| Database jobs (the built-in entry) | 数据库任务 | 資料庫任務 |
| File copy (the built-in entry) | 文件复制 | 檔案複製 |
| domain | 域名 | 網域 |
| route | 路由 | 路由 |
| tag (of an image) | 标签 | 標籤 |
| package (on GitHub) | 软件包 | 套件 |
| volume | 数据卷 | 磁碟區 |
| bind (an address, a mount) | 绑定 | 繫結 |
| entrypoint | 入口点 | 進入點 |
| argument | 参数 | 引數 |
| run as | 运行身份 | 執行身分 |
| health rule action | 操作 | 動作 |
| connected app | 已连接的应用 | 已連結的應用程式 |
| account | 账户 | 帳號 |
| console | 控制台 | 主控台 |
| sign in, sign out | 登录、退出登录 | 登入、登出 |
| sign-in method | 登录方式 | 登入方式 |
| add, remove (a sign-in method) | 添加、移除 | 新增、移除 |
| email (address) | 邮箱 | 電子郵件 |
| password | 密码 | 密碼 |
| user (someone with an account) | 用户 | 使用者 |
| username | 用户名 | 使用者名稱 |
| token (of a registry login) | 令牌 | 權杖 |
| role | 角色 | 角色 |
| invite, invite link | 邀请、邀请链接 | 邀請、邀請連結 |
| transfer ownership | 转让所有权 | 轉移擁有權 |
| leave (a host, an organization) | 退出 | 離開 |
| file | 文件 | 檔案 |
| settings | 设置 | 設定 |
| server | 服务器 | 伺服器 |
| config file | 配置文件 | 設定檔 |
| apply (a policy, a config file) | 应用 | 套用 |
| staged (change) | 暂存 | 暫存 |
| pattern (of images) | 匹配规则 | 比對規則 |
| unit (systemd) | 单元 | 單元 |
| snapshot, sample | 快照、采样 | 快照、取樣 |
| reclaim (disk space) | 回收 | 回收 |
| build cache | 构建缓存 | 建置快取 |
| certificate | 证书 | 憑證 |
| thread (of a process) | 线程 | 執行緒 |
| load (of a CPU) | 负载 | 負載 |
| uptime | 运行时间 | 運作時間 |
| subnet | 子网 | 子網路 |
| link (in a mail) | 链接 | 連結 |
| feedback, report (about Deploybot) | 反馈 | 意見回饋 |
| code (of a report) | 代码 | 代碼 |
| Visitor questions (the page) | 访客问题 | 訪客問題 |
| visitor (of the website or the demo) | 访客 | 訪客 |
| weekly summary | 每周总结 | 每週總結 |
| assign (a domain to a project) | 分配 | 指派 |
| verify (a domain) | 验证 | 驗證 |
| lapsed (domain) | 已失效 | 已失效 |
| record (in DNS) | 记录 | 記錄 |
| retention (of metrics) | 保留 | 保留 |
| slug | slug | slug |
| request (an agent's, for a value, a file or a setup) | 请求 | 請求 |
| decline (a request) | 拒绝 | 拒絕 |
| step (of a setup) | 步骤 | 步驟 |
| wildcard | 通配符 | 萬用字元 |
| check (a host) | 检查 | 檢查 |
| worth a look (a mark in the host check) | 值得留意 | 值得留意 |
| leftover | 遗留 | 遺留 |
| security scan | 安全扫描 | 安全掃描 |
| SSH relay | SSH 中继 | SSH 中繼 |
| SSH access | SSH 访问 | SSH 存取 |
| SSH (the tab) | SSH | SSH |
| terminal | 终端 | 終端機 |
| SSH session | SSH 会话 | SSH 工作階段 |
| setup page (of the approval site) | 设置页面 | 設定頁面 |
| start script, block (to run on a server) | 启动脚本、脚本 | 啟動指令碼、指令碼 |
| console session | 控制台会话 | 主控台工作階段 |
| database | 数据库 | 資料庫 |
| backup | 备份 | 備份 |
| restore (a backup) | 恢复 | 復原 |
| restore test | 恢复测试 | 復原測試 |
| small copy (of a picture sent with a report) | 小尺寸副本 | 小尺寸副本 |
| safety copy (before a restore) | 安全副本 | 安全複本 |
| move (a database) | 迁移 | 遷移 |
| rehearsal (of a move) | 演练 | 演練 |
| recovery key | 恢复密钥 | 復原金鑰 |
| saved secret (beside the keys that lock it) | 机密 | 機密 |
| backup storage | 备份存储 | 備份儲存空間 |
| bucket (S3) | 存储桶 | 儲存貯體 |
| schema (of a database) | 模式 | 結構描述 |
| table, row (of a database) | 表、行 | 資料表、列 |
| schedule | 计划 | 排程 |
| statement (of SQL) | 语句 | 陳述式 |
| column (of a table in a database) | 列 | 欄位 |
| login (of a database) | 登录名 | 登入身分 |
| run (SQL) | 运行 | 執行 |

| State | Simplified | Traditional |
|---|---|---|
| online | 在线 | 線上 |
| offline | 离线 | 離線 |
| asleep | 休眠 | 休眠 |
| up | 正常 | 正常 |
| down | 异常 | 異常 |
| succeeded | 成功 | 成功 |
| failed | 失败 | 失敗 |
| rolled back | 已回滚 | 已還原 |
| stopped | 已停止 | 已停止 |
| revoked | 已撤销 | 已撤銷 |
| timeout | 超时 | 逾時 |

| Button | Simplified | Traditional |
|---|---|---|
| Save | 保存 | 儲存 |
| Cancel | 取消 | 取消 |
| Delete | 删除 | 刪除 |
| Remove | 移除 | 移除 |
| Create | 创建 | 建立 |
| Add | 添加 | 新增 |
| Deny | 拒绝 | 拒絕 |
| New | 新建 | 新增 |
| Refresh | 刷新 | 重新整理 |
| Generate | 生成 | 產生 |
| Rename | 重命名 | 重新命名 |
| Start | 启动 | 啟動 |
| Stop | 停止 | 停止 |
| Restart | 重启 | 重新啟動 |
| Protected, protection | 受保护、保护 | 受保護、保護 |
| Lock, unlock (a project) | 锁定、解锁 | 鎖定、解鎖 |
| Turn on, turn off | 开启、关闭 | 開啟、關閉 |
| Replace (a saved key) | 替换 | 取代 |
| Clear (a saved key) | 清除 | 清除 |

## One name for the assistant

Every AI chat of ours has one name, in every text a person can read: **Assistant**, 助手, 助理 (Joe, 2026-12-29). That
holds for the console, the demo, `/ask` and deploybot.dev, for emails, docs and the Privacy Policy, and for what the
assistant writes about itself (`support.AssistantName`). Do not write support chat, support agent, deploy chat, deploy
agent or chatbot. "Chat" (对话, 對話) is one conversation, as in My chats. "AI agent" stays the person's own agent, which
is something else. Code names such as the setting `support-agent` stay. `tests/i18n.test.ts` checks the texts.

## Not translated

- Product and tool names: Deploybot, bot-agent, GitHub, Google, Docker, systemd, MCP, API. The host's agent is "agent"; a person's assistant is always "AI agent".
- Commands, file names and config keys (`runner.toml`, `agent_upgrade`), and anything in `<code>`.
- What a person typed (host, project and entry names), log lines, the changelog on What's new, and the API's own messages.

## Writing

- Full-width punctuation in a Chinese sentence: ，。：；？！（）. Quotes are “” in Simplified and 「」 in Traditional. No 【】.
- A space between Chinese and Latin letters or numbers: "升级到 0.2.30", "5 分鐘前". None beside full-width punctuation.
- Address the person as 你, not 您. A button is a verb with no full stop; a sentence ends with 。
- A confirmation asks: "要移除……吗？", "要移除……嗎？"
- A sentence with a value keeps its `{name}`; move it to where Chinese wants it.
- A count needs only the `_other` key. Chinese has one form.
