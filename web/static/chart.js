(function(){
var D=JSON.parse(document.getElementById('d').textContent);
var nf=new Intl.NumberFormat('fa-IR',{maximumFractionDigits:2});
var mb=function(v){return v>=1024?nf.format(Math.round(v/1024*100)/100)+' گیگابایت':nf.format(Math.round(v))+' مگابایت'};
var ax=function(v){return v>=1024?nf.format(Math.round(v/1024*10)/10)+' گ':nf.format(Math.round(v))+' م'};
var TZ='Asia/Tehran';
var fDay=new Intl.DateTimeFormat('fa-IR-u-ca-persian',{timeZone:TZ,month:'long',day:'numeric'});
var fDayS=new Intl.DateTimeFormat('fa-IR-u-ca-persian',{timeZone:TZ,month:'numeric',day:'numeric'});
var fTime=new Intl.DateTimeFormat('fa-IR',{timeZone:TZ,hour:'2-digit',minute:'2-digit',hourCycle:'h23'});
var fHour=new Intl.DateTimeFormat('fa-IR',{timeZone:TZ,hour:'2-digit',hourCycle:'h23'});
function nice(v){if(v<=0)return 1;var s=v>=1024?1024:1;v/=s;var e=Math.pow(10,Math.floor(Math.log10(v)));var m=[1,1.2,1.5,2,2.5,3,4,5,8,10];for(var i=0;i<m.length;i++){if(v<=m[i]*e)return m[i]*e*s}return 10*e*s}
var NS='http://www.w3.org/2000/svg';
var esc=function(s){return String(s).replace(/[&<>"']/g,function(c){return '&#'+c.charCodeAt(0)+';'})};
function el(n,a,p){var e=document.createElementNS(NS,n);for(var k in a)e.setAttribute(k,a[k]);if(p)p.appendChild(e);return e}
function setup(id,cfg){
 var box=document.getElementById(id);if(!box)return;
 if(!cfg.pts.length){box.style.height='auto';box.innerHTML='<p class="empty">هنوز داده‌ای برای این بازه نیست.</p>';return}
 var tip=document.createElement('div');tip.className='tip';
 function draw(){
  box.innerHTML='';box.appendChild(tip);
  var W=box.clientWidth,H=box.clientHeight,pl=50,pr=8,pt=12,pb=28,pw=W-pl-pr,ph=H-pt-pb;
  var svg=el('svg',{width:W,height:H,viewBox:'0 0 '+W+' '+H},box);
  var mx=nice(Math.max.apply(null,cfg.pts.map(function(p){return p[1]})));
  var y=function(v){return pt+ph-v/mx*ph};
  for(var i=0;i<=4;i++){var yy=pt+ph*i/4;el('line',{class:'grid',x1:pl,x2:W-pr,y1:yy,y2:yy},svg);
   el('text',{class:'ax',x:pl-6,y:yy+4,'text-anchor':'end'},svg).textContent=ax(mx*(4-i)/4)}
  var sel,cur,dot,xs=[];
  if(cfg.type==='step'){
   var span=cfg.to-cfg.from||1,x=function(t){return pl+Math.max(0,Math.min(1,(t-cfg.from)/span))*pw};
   var d='M'+x(cfg.pts[0][0])+' '+y(cfg.pts[0][1]),a='M'+x(cfg.pts[0][0])+' '+(pt+ph)+' L'+x(cfg.pts[0][0])+' '+y(cfg.pts[0][1]);
   for(var j=1;j<cfg.pts.length;j++){var s=' H'+x(cfg.pts[j][0])+' V'+y(cfg.pts[j][1]);d+=s;a+=s}
   d+=' H'+x(cfg.to);a+=' H'+x(cfg.to)+' V'+(pt+ph)+' Z';
   el('path',{class:'area',d:a},svg);el('path',{class:'line',d:d},svg);
   var n=W<420?3:4;
   for(var k=0;k<=n;k++){var t=cfg.from+span*k/n,tx=x(t);
    var lb=span<=36*36e5?fTime.format(t):fDayS.format(t);
    el('text',{class:'ax',x:tx,y:H-8,'text-anchor':k===0?'start':k===n?'end':'middle'},svg).textContent=lb}
   cur=el('line',{class:'cur',y1:pt,y2:pt+ph,style:'display:none'},svg);
   dot=el('circle',{class:'dot',r:5,style:'display:none'},svg);
   var at=function(t){var lo=0,hi=cfg.pts.length-1;if(t<cfg.pts[0][0])return cfg.pts[0];while(lo<hi){var m=(lo+hi+1)>>1;if(cfg.pts[m][0]<=t)lo=m;else hi=m-1}return cfg.pts[lo]};
   xs=function(px){var t=cfg.from+(Math.max(pl,Math.min(W-pr,px))-pl)/pw*span,p=at(t);
    var cx=x(t);cur.setAttribute('x1',cx);cur.setAttribute('x2',cx);cur.style.display='';
    dot.setAttribute('cx',cx);dot.setAttribute('cy',y(p[1]));dot.style.display='';
    return {x:cx,html:'<b>'+mb(p[1])+'</b>'+fDay.format(t)+' · '+fTime.format(t)}};
  }else{
   var n2=cfg.pts.length,slot=pw/n2,bw=Math.max(3,slot*.72),rects=[],st=cfg.stack;
   var every=Math.max(1,Math.ceil(n2/Math.floor(pw/(cfg.lw||44))));
   cfg.pts.forEach(function(p,i){var bx=pl+slot*i+(slot-bw)/2,els=[];
    if(st){var y0=pt+ph;st.forEach(function(sg){var h=sg.v[i]/mx*ph;if(h>0){y0-=h;els.push(el('rect',{class:'bar',style:'fill:'+sg.c,x:bx,y:y0,width:bw,height:Math.max(h,1),rx:1.5},svg))}});
     if(p[2])els.push(el('rect',{class:'bar hot',x:bx,y:y0-3,width:bw,height:3,rx:1},svg));
     if(!els.length)els.push(el('rect',{class:'bar',x:bx,y:pt+ph-.5,width:bw,height:.5},svg))}
    else{var h=Math.max(p[1]/mx*ph,p[1]>0?1.5:0.5);els.push(el('rect',{class:'bar'+(p[2]?' hot':''),x:bx,y:pt+ph-h,width:bw,height:h,rx:2},svg))}
    rects.push(els);
    if((n2-1-i)%every===0)el('text',{class:'ax',x:bx+bw/2,y:H-8,'text-anchor':'middle'},svg).textContent=cfg.lab(p[0])});
   xs=function(px){var i=Math.max(0,Math.min(n2-1,Math.floor((px-pl)/slot)));
    if(sel)sel.forEach(function(e){e.classList.remove('sel')});sel=rects[i];sel.forEach(function(e){e.classList.add('sel')});
    var p=cfg.pts[i],h='<b>'+mb(p[1])+'</b>'+cfg.tipLab(p[0])+(p[2]?' · غیرعادی':'');
    if(st){st.slice().reverse().forEach(function(sg){if(sg.v[i]>0)h+='<br><i style="display:inline-block;width:8px;height:8px;border-radius:2px;background:'+sg.c+'"></i> <bdi>'+esc(sg.n)+'</bdi>: '+mb(sg.v[i])})}
    return {x:pl+slot*(i+.5),html:h}};
  }
  function show(ev){var r=svg.getBoundingClientRect(),px=ev.clientX-r.left,o=xs(px);
   tip.innerHTML=o.html;tip.style.display='block';
   var tw=tip.offsetWidth,l=Math.max(0,Math.min(W-tw,o.x-tw/2));tip.style.left=l+'px';tip.style.top='0px'}
  function hide(){tip.style.display='none';if(sel){sel.forEach(function(e){e.classList.remove('sel')});sel=null}if(cur){cur.style.display='none';dot.style.display='none'}}
  svg.addEventListener('pointerdown',show);svg.addEventListener('pointermove',function(e){if(e.pointerType==='mouse'||e.buttons||e.pressure>0)show(e)});
  svg.addEventListener('pointerleave',function(e){if(e.pointerType==='mouse')hide()});
  document.addEventListener('pointerdown',function(e){if(!box.contains(e.target))hide()});
 }
 draw();var lw=box.clientWidth;
 window.addEventListener('resize',function(){if(box.clientWidth!==lw){lw=box.clientWidth;draw()}});
}
var COL=['#6a5cbf','#f59e0b','#10b981','#ef4444','#0ea5e9','#a855f7'];
function stackOf(key){if(!D.pk||D.pk.length<2)return null;return D.pk.map(function(p,i){return {n:p.n,c:COL[i%COL.length],v:p[key]}})}
function legend(id){var st=stackOf('hour');if(!st)return;var box=document.getElementById(id);if(!box)return;var d=document.createElement('div');d.className='pkleg';d.innerHTML=st.map(function(g){return '<span><i style="background:'+g.c+'"></i><bdi>'+esc(g.n)+'</bdi></span>'}).join('');box.parentNode.insertBefore(d,box.nextSibling)}
setup('c-rem',{type:'step',pts:D.rem,from:D.from,to:D.to});
(D.pk||[]).forEach(function(p,i){setup('c-pk-'+i,{type:'step',pts:p.rem,from:D.from,to:D.to})});
setup('c-hour',{type:'bar',pts:D.hour,stack:stackOf('hour'),lw:36,lab:function(t){return fHour.format(t)},tipLab:function(t){return fDay.format(t)+' · ساعت '+fHour.format(t)}});
setup('c-day',{type:'bar',pts:D.day,stack:stackOf('day'),lw:46,lab:function(t){return fDayS.format(t)},tipLab:function(t){return fDay.format(t)}});
legend('c-hour');legend('c-day');
})();

