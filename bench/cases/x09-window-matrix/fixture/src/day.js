// The reporting day of an instant, in the time zone the report is configured with.
//
// The day is the calendar day of the configured zone, never the day of the machine the report runs on, and the
// module reads no environment: no process time zone, no current locale, no clock.

function parts(instant, timeZone) {
  return new Intl.DateTimeFormat('en-CA', {
    timeZone,
    year: 'numeric',
    month: '2-digit',
    day: '2-digit',
  }).formatToParts(instant);
}

export function localDay(instant, timeZone) {
  const found = parts(instant, timeZone);
  const part = (type) => found.find((p) => p.type === type)?.value ?? '';
  return `${part('year').padStart(4, '0')}-${part('month')}-${part('day')}`;
}

export function reportHeader(instant, timeZone) {
  return `Report ${localDay(instant, timeZone)}`;
}

export function windowLabel(from, to, timeZone) {
  return `${localDay(from, timeZone)}..${localDay(to, timeZone)}`;
}
