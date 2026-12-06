// @bun
function j(f){return JSON.stringify(f,(g,c)=>c instanceof Uint8Array?{__bytes:Buffer.from(c).toString("base64")}:c)}function p(f){return JSON.parse(f,(g,c)=>c&&typeof c==="object"&&typeof c.__bytes==="string"?new Uint8Array(Buffer.from(c.__bytes,"base64")):c)}
export{j as a,p as b};
