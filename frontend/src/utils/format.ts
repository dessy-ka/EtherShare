export function formatBytes(bytes: number): string {
  if (!bytes || bytes <= 0) return '0 B';
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${Math.max(1, Math.round(bytes / 1024))} KB`;
  if (bytes < 1024 * 1024 * 1024) return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
  return `${(bytes / (1024 * 1024 * 1024)).toFixed(2)} GB`;
}

export function formatSpeed(bps: number): string {
  if (!bps || bps <= 0) return '0 MB/s';
  if (bps < 1024 * 1024) return `${(bps / 1024).toFixed(1)} KB/s`;
  return `${(bps / (1024 * 1024)).toFixed(1)} MB/s`;
}

export function formatETA(seconds: number): string {
  if (!seconds || seconds <= 0) return 'Calculating…';
  if (seconds < 60) return `ETA · ${seconds} sec`;
  const mins = Math.floor(seconds / 60);
  const secs = seconds % 60;
  return `ETA · ${mins}m ${secs}s`;
}

export function fileIcon(name: string, isDir?: boolean): string {
  if (isDir) return '📁';
  const ext = (name.split('.').pop() || '').toLowerCase();
  const map: Record<string, string> = {
    pdf: '📕',
    doc: '📝',
    docx: '📝',
    txt: '📃',
    rtf: '📃',
    xls: '📊',
    xlsx: '📊',
    csv: '📊',
    ppt: '📽️',
    pptx: '📽️',
    jpg: '🖼️',
    jpeg: '🖼️',
    png: '🖼️',
    gif: '🖼️',
    webp: '🖼️',
    mp4: '🎬',
    mov: '🎬',
    mp3: '🎵',
    wav: '🎵',
    zip: '🗜️',
    rar: '🗜️',
    '7z': '🗜️',
    exe: '⚙️',
    js: '💻',
    ts: '💻',
    tsx: '💻',
    go: '💻',
    html: '🌐',
    css: '🎨',
    py: '🐍',
  };
  return map[ext] || '📄';
}
