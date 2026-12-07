export function elapsedDuration(startedAt, now = Date.now()) {
  const started = Date.parse(startedAt);
  const current = now instanceof Date ? now.getTime() : Number(now);
  if (!Number.isFinite(started) || !Number.isFinite(current)) return 'unknown';

  const totalSeconds = Math.max(0, Math.floor((current - started) / 1000));
  const days = Math.floor(totalSeconds / 86400);
  const hours = Math.floor((totalSeconds % 86400) / 3600);
  const minutes = Math.floor((totalSeconds % 3600) / 60);
  const seconds = totalSeconds % 60;
  const padded = (value) => String(value).padStart(2, '0');

  if (days > 0) return `${days}d ${padded(hours)}h ${padded(minutes)}m ${padded(seconds)}s`;
  if (hours > 0) return `${hours}h ${padded(minutes)}m ${padded(seconds)}s`;
  if (minutes > 0) return `${minutes}m ${padded(seconds)}s`;
  return `${seconds}s`;
}
