/** Classes for kit `DataTable` cells that the kit does not give yet (product-kit phase 3, DD 0t9w). */

/**
 * A link in a kit `DataTable` cell: 44 px tall to tap when rows stack below 640 px, as the local table's rows were.
 * A stand-in until the kit does it (Product Kit DD l9ev); drop it then.
 */
export const CELL_LINK = 'text-primary underline-offset-4 hover:underline max-sm:inline-flex max-sm:min-h-11 max-sm:items-center';

/**
 * A kit `DataTable` column whose cells cut long text with "…" (`truncate`, as `CommandText` does): when rows stack
 * below 640 px the text wraps instead, since the row has the room, as the local table's stacked rows did. A stand-in
 * until the kit does it (Product Kit DD gee3); drop it then.
 */
export const CELL_UNCUT =
	'max-sm:[&_.truncate]:max-w-none max-sm:[&_.truncate]:overflow-visible max-sm:[&_.truncate]:whitespace-normal max-sm:[&_.truncate]:[text-overflow:clip] max-sm:[&_.truncate]:[overflow-wrap:anywhere]';
