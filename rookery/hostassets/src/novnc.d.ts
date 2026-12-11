// What the assets use of noVNC, which ships no types.
declare module '@novnc/novnc' {
  import type { Rfb } from './desktop'
  const RFB: new (target: unknown, channel: unknown, options?: { credentials?: { password?: string } }) => Rfb
  export default RFB
}
