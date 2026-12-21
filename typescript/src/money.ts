import type { Money } from './types.js';

const NANO = 1_000_000_000n;
const PATTERN = /^(-)?(\d+)(?:\.(\d{1,9}))?$/;

/**
 * Parses a USD decimal string (`cost`, `balance`, a price) into integer nano-dollars, so amounts
 * can be summed exactly: `toNanoUSD("1.3955") === 1_395_500_000n`. Never use floats for money.
 */
export function toNanoUSD(amount: string): bigint {
  const m = PATTERN.exec(amount.trim());
  if (!m) throw new TypeError(`not a USD amount: ${JSON.stringify(amount)}`);
  const value = BigInt(m[2]!) * NANO + BigInt((m[3] ?? '').padEnd(9, '0'));
  return m[1] ? -value : value;
}

/**
 * Formats nano-dollars as the platform shows amounts: 4 decimals, rounded up to the next $0.0001
 * (towards +∞), e.g. `formatUSD(1_395_400_001n) === "1.3955"`.
 */
export function formatUSD(nano: bigint): Money {
  const step = 100_000n; // $0.0001
  let units = nano / step;
  if (nano % step !== 0n && nano > 0n) units += 1n;
  const neg = units < 0n;
  const abs = neg ? -units : units;
  const whole = abs / 10_000n;
  const frac = (abs % 10_000n).toString().padStart(4, '0');
  return `${neg ? '-' : ''}${whole}.${frac}`;
}
