const UNITS = ['B', 'KB', 'MB', 'GB', 'TB'];

export function formatBytes(bytes: number): string {
  if (!bytes || bytes <= 0) return '0 B';
  let value = bytes;
  let unit = 0;
  // Step up as soon as the rounded value would read 1024 of the smaller unit.
  while (unit < UNITS.length - 1 && Math.round(value * 10) / 10 >= 1024) {
    value /= 1024;
    unit++;
  }
  if (unit === 0) return `${Math.round(value)} B`;
  if (unit === 1) return `${Math.max(1, Math.round(value))} KB`;
  return `${value.toFixed(unit >= 3 ? 2 : 1)} ${UNITS[unit]}`;
}

export function formatSpeed(bps: number): string {
  if (!bps || bps <= 0) return '—';
  if (bps < 1024 * 1024) return `${(bps / 1024).toFixed(1)} KB/s`;
  return `${(bps / (1024 * 1024)).toFixed(1)} MB/s`;
}

export function formatETA(seconds: number): string {
  if (!seconds || seconds <= 0) return 'Calculating…';
  if (seconds < 60) return `ETA · ${Math.round(seconds)} sec`;
  const total = Math.round(seconds);
  const hours = Math.floor(total / 3600);
  const mins = Math.floor((total % 3600) / 60);
  const secs = total % 60;
  return hours > 0 ? `ETA · ${hours}h ${mins}m` : `ETA · ${mins}m ${secs}s`;
}
