// @bun
import"./main-esf82ygr.js";import{C}from"./main-40q6kmdb.js";import{R,S}from"./main-wweqvb3k.js";import"./main-cvr30nkq.js";var i=(e)=>process.stdout.write(`${R(e)}
`),a,c=(e)=>{a=e},f=Bun.stdin.stream().getReader(),m=new TextDecoder,r="",d;(async()=>{for(;;){let{done:e,value:s}=await f.read();if(e)break;r+=m.decode(s,{stream:!0});for(;;){let o=r.indexOf(`
`);if(o<0)break;let n=r.slice(0,o);if(r=r.slice(o+1),!n)continue;let t=S(n);if(t.type==="start"){d=t.data,C(d,i,c);continue}a?.(t)}}})();
