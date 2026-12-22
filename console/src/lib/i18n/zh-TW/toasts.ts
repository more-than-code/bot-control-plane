import type en from '../en/toasts';

export default {
	toast_saved: '已儲存 {name}。',
	toast_saved_health: '已儲存健康檢查。',
	toast_saved_routes: '已儲存公開位址。',
	toast_saved_alerts: '已儲存警示設定。',
	toast_member_added: '已加入 {email}。',
	toast_host_renamed: '已將 {from} 重新命名為 {to}。',
	toast_removed: '已移除 {name}。',
	toast_version_deleted_other: '已刪除版本 {digest}（{count} 個標籤）。',
	toast_verified: '已驗證 {name}。',
	toast_cloned: '已將 {source} 複製為 {name}。',
	toast_agent_upgraded: '{host}：{text}',
	toast_container_removed: '已從 {host} 移除 {entry}。'
} satisfies Partial<Record<keyof typeof en, string>>;
