import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';

const guide = readFileSync(resolve(process.cwd(), '../docs/site/src/content/docs/self-host/kubernetes.mdx'), 'utf8');
const blocks = [...guide.matchAll(/```sh\n([\s\S]*?)```/g)].map((match) => match[1].split('\n').map((line) => line.trim()).filter(Boolean));

function fromGuide(command: string): string {
  if (!blocks.some((lines) => lines.includes(command))) {
    throw new Error(`The website shows "${command}", which the self-host guide in the docs no longer gives as a step`);
  }
  return command;
}

export const commands = [fromGuide("curl -sfL https://get.k3s.io | INSTALL_K3S_VERSION='v1.37.4+k3s1' sh -s - server"), fromGuide('curl -fsSL https://raw.githubusercontent.com/helm/helm/main/scripts/get-helm-4 | bash -s -- --version v4.3.3'), fromGuide('helm install fidraq oci://ghcr.io/fidraq/charts/fidraq --values fidraq.yaml')].join('\n');
