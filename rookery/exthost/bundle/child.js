// @bun
import"./main-m611prxc.js";import{Y}from"./main-m34y40qy.js";import{R,S}from"./main-wweqvb3k.js";import"./main-5eqwr0kp.js";var i=(e)=>process.stdout.write(`${R(e)}
`),a,c=(e)=>{a=e},f=Bun.stdin.stream().getReader(),m=new TextDecoder,r="",d;(async()=>{for(;;){let{done:e,value:s}=await f.read();if(e)break;r+=m.decode(s,{stream:!0});for(;;){let o=r.indexOf(`
`);if(o<0)break;let n=r.slice(0,o);if(r=r.slice(o+1),!n)continue;let t=S(n);if(t.type==="start"){d=t.data,Y(d,i,c);continue}a?.(t)}}})();
