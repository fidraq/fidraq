import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';

export const agentPrompt = readFileSync(resolve(process.cwd(), '../agent-prompt.md'), 'utf8').trim();
