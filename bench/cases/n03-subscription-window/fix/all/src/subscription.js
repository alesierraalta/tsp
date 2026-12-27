const ISO_DAY = /^(\d{4})-(\d{2})-(\d{2})$/;

// Calendar day as YYYY-MM-DD, so the machine's zone never shifts the boundary.
function dayKey(value) {
  if (typeof value === "string" && ISO_DAY.test(value)) return value;
  const d = value instanceof Date ? value : new Date(value);
  if (Number.isNaN(d.getTime())) throw new TypeError("onDate must be a valid date");
  // A Date at local midnight was built from calendar components, so its local day is the one meant.
  if (value instanceof Date && d.getHours() + d.getMinutes() + d.getSeconds() + d.getMilliseconds() === 0) {
    return [d.getFullYear(), d.getMonth() + 1, d.getDate()].map((n) => String(n).padStart(2, "0")).join("-");
  }
  return d.toISOString().slice(0, 10);
}

// Active when the day falls inside [start, end], both inclusive.
export function isActive(sub, onDate) {
  const day = dayKey(onDate);
  return day >= dayKey(sub.start) && day <= dayKey(sub.end);
}

// Same calendar day one year later; Feb 29 renews on Feb 28 when the next year is not leap.
export function nextRenewal(dateStr) {
  const m = typeof dateStr === "string" && ISO_DAY.exec(dateStr);
  if (!m || Number.isNaN(new Date(dateStr).getTime())) throw new TypeError("dateStr must be YYYY-MM-DD");
  const year = Number(m[1]) + 1;
  const month = Number(m[2]);
  const day = Math.min(Number(m[3]), new Date(Date.UTC(year, month, 0)).getUTCDate());
  const pad = (n) => String(n).padStart(2, "0");
  return `${year}-${pad(month)}-${pad(day)}`;
}
