// @bun
import{a,b as d}from"./main-fzkq8xay.js";import{c as i}from"./main-2zj90523.js";import"./main-p6f1bppw.js";import"./main-1nssw8yn.js";import"./main-jhr8849z.js";import"./main-vmr3nsz9.js";import"./main-scmbhrx4.js";var u=(e)=>process.stdout.write(`${a(e)}
`),c,m=(e)=>{c=e},p=Bun.stdin.stream().getReader(),k=new TextDecoder,r="",n;(async()=>{for(;;){let{done:e,value:f}=await p.read();if(e)break;r+=k.decode(f,{stream:!0});for(;;){let t=r.indexOf(`
`);if(t<0)break;let s=r.slice(0,t);if(r=r.slice(t+1),!s)continue;let o=d(s);if(o.type==="start"){n=o.data,i(n,u,m);continue}c?.(o)}}})();
