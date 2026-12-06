// @bun
function R(r){return JSON.stringify(r,(t,e)=>e instanceof Uint8Array?{__bytes:Buffer.from(e).toString("base64")}:e)}function S(r){return JSON.parse(r,(t,e)=>e&&typeof e==="object"&&typeof e.__bytes==="string"?new Uint8Array(Buffer.from(e.__bytes,"base64")):e)}
export{R,S};
