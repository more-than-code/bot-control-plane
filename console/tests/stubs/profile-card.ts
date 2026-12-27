/** Stands for the kit's `ProfileCard` (tested in the kit): keeps what the page passed it, so a test can call back. */
export const card: { props: Record<string, any> | null } = { props: null };

export function ProfileCard(_renderer: unknown, props: Record<string, any>): void {
	card.props = props;
}
