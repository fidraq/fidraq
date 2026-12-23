import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';

const guide = readFileSync(resolve(process.cwd(), '../docs/site/src/content/docs/self-host/compose.mdx'), 'utf8');
const blocks = [...guide.matchAll(/```sh\n([\s\S]*?)```/g)].map((match) => match[1].split('\n').map((line) => line.trim()).filter(Boolean));

function fromGuide(command: string): string {
  if (!blocks.some((lines) => lines.includes(command))) {
    throw new Error(`The website shows "${command}", which the Compose guide in the docs no longer gives as a step`);
  }
  return command;
}

export const commands = [fromGuide('git clone --depth 1 https://github.com/fidraq/fidraq.git'), fromGuide('cd fidraq/deploy/compose'), fromGuide('cp .env.example .env'), fromGuide('docker compose up -d')].join('\n');
