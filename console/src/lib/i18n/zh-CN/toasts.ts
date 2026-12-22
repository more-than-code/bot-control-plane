import type en from '../en/toasts';

export default {
	toast_saved: '已保存 {name}。',
	toast_saved_health: '已保存健康检查。',
	toast_saved_routes: '已保存公开地址。',
	toast_saved_alerts: '已保存告警设置。',
	toast_member_added: '已添加 {email}。',
	toast_host_renamed: '已将 {from} 重命名为 {to}。',
	toast_removed: '已移除 {name}。',
	toast_version_deleted_other: '已删除版本 {digest}（{count} 个标签）。',
	toast_verified: '已验证 {name}。',
	toast_cloned: '已将 {source} 克隆为 {name}。',
	toast_agent_upgraded: '{host}：{text}',
	toast_container_removed: '已从 {host} 移除 {entry}。'
} satisfies Partial<Record<keyof typeof en, string>>;
