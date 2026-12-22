export function formatMixLabel(balance: number): string {
  const voicePct = Math.round(Math.max(0, Math.min(1, balance)) * 100);
  const gamePct = 100 - voicePct;
  if (voicePct === 50) return "Balanced (50/50)";
  return `Game ${gamePct}% / Voice ${voicePct}%`;
}
