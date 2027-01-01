export type Finish = 'silver' | 'black';

export const finishes: Record<'light' | 'dark', Finish> = { light: 'silver', dark: 'black' };

export const bezel = { width: 1350, height: 2760 } as const;
export const screen = { left: 72, top: 69, width: 1206, height: 2622, radius: 170 } as const;
export const ground = { top: 0.008, right: 0.0185, bottom: 0.0084, left: 0.012, radius: 0.19 } as const;

export const bezelName = (finish: Finish) => `iphone-18-pro-${finish}-portrait.png`;
