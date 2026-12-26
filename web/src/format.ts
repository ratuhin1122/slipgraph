const dayFormat = new Intl.DateTimeFormat('en-US', { month: 'short', day: 'numeric', year: 'numeric', timeZone: 'UTC' });
const shortFormat = new Intl.DateTimeFormat('en-US', { month: 'short', day: 'numeric', timeZone: 'UTC' });
/** Calendar day in UTC, the zone every schedule date uses. */
export function day(iso: string) { return dayFormat.format(new Date(iso)); }
export function shortDay(iso: string | number) { return shortFormat.format(new Date(iso)); }
export function moment(iso: string) { return new Date(iso).toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' }); }
