import type { SelectedFileInfo } from '../types/ethershare';

export interface RejectedItem {
  item: SelectedFileInfo;
  reason: 'duplicate' | 'inside-folder' | 'contains-selected';
}

export interface MergeResult {
  next: SelectedFileInfo[];
  rejected: RejectedItem[];
}

// Windows paths are case-insensitive and may use either slash.
function key(path: string): string {
  return path.replace(/\\/g, '/').replace(/\/+$/, '').toLowerCase();
}

function isInside(child: string, folder: string): boolean {
  return child.startsWith(`${folder}/`);
}

/**
 * Adds newly chosen items to the list, refusing the ones that would be sent twice:
 * the same item again, an item inside a folder that is already chosen, or a folder
 * that contains items that are already chosen.
 */
export function mergeSelection(current: SelectedFileInfo[], incoming: SelectedFileInfo[]): MergeResult {
  const next = [...current];
  const rejected: RejectedItem[] = [];

  for (const item of incoming) {
    const k = key(item.path);
    const exact = next.some((x) => key(x.path) === k);
    if (exact) {
      rejected.push({ item, reason: 'duplicate' });
    } else if (next.some((x) => x.is_dir && isInside(k, key(x.path)))) {
      rejected.push({ item, reason: 'inside-folder' });
    } else if (item.is_dir && next.some((x) => isInside(key(x.path), k))) {
      rejected.push({ item, reason: 'contains-selected' });
    } else {
      next.push(item);
    }
  }
  return { next, rejected };
}

/** A short message for the items that were refused, or '' when nothing was. */
export function rejectionMessage(rejected: RejectedItem[]): string {
  if (rejected.length === 0) return '';
  if (rejected.length > 1) return `${rejected.length} items were already in the list.`;
  const { item, reason } = rejected[0];
  if (reason === 'inside-folder') return `"${item.name}" is already inside a folder in the list.`;
  if (reason === 'contains-selected') return `Some files in "${item.name}" are already in the list. Remove them first.`;
  return `"${item.name}" is already in the list.`;
}
