// Flat snapshots from HTTP and native IPC are new objects on every read.
// Compare their values without stringifying the whole response on each poll.
export function sameRows<T extends object>(before: T[], after: T[]) {
  return before === after || (before.length === after.length && before.every((old, i) => {
    const row = after[i];
    if (row === old) return true;
    const keys = Object.keys(old) as (keyof T)[];
    return keys.length === Object.keys(row).length &&
      keys.every(key => Object.hasOwn(row, key) && Object.is(old[key], row[key]));
  }));
}
