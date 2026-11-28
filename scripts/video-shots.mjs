// Reads the shot list from docs/video-script.md: the table rows are the single source for the captions
// and the seconds each one is held. Exports parseShots(markdown) -> [{id, seconds, screen, caption}].
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { dirname, join } from 'node:path';

export const scriptPath = join(dirname(fileURLToPath(import.meta.url)), '..', 'docs', 'video-script.md');

export function parseShots(markdown) {
  const shots = [];
  for (const line of markdown.split('\n')) {
    const cells = line.split('|').map((c) => c.trim());
    // A row is: '' | id | seconds | screen | caption | ''
    if (cells.length !== 6 || !/^\d+[a-z]?$/.test(cells[1]) || !/^\d+$/.test(cells[2])) { continue; }
    shots.push({ id: cells[1], seconds: Number(cells[2]), screen: cells[3], caption: cells[4] });
  }
  if (shots.length === 0) { throw new Error('no shot rows found in docs/video-script.md'); }
  return shots;
}

export const loadShots = () => parseShots(readFileSync(scriptPath, 'utf8'));

// shotRows returns the rows of one shot number, in order: shotRows(shots, 3) is 3a to 3e.
export const shotRows = (shots, n) => shots.filter((s) => parseInt(s.id, 10) === n);
