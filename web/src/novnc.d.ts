// noVNC ships no types; vnc.ts says what it uses of RFB (RfbLike).
declare module "@novnc/novnc/lib/rfb" {
  const RFB: unknown
  export default RFB
}
