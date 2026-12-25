const {execFileSync}=require("node:child_process");

// Two vector pages with distinct fills and an inert URI annotation.
function documentBytes() {
  const objects=[
    "<< /Type /Catalog /Pages 2 0 R >>",
    "<< /Type /Pages /Count 2 /Kids [3 0 R 4 0 R] >>",
    ...[5,6].map(id=>`<< /Type /Page /Parent 2 0 R /MediaBox [0 0 400 240] /Resources << /Font << /F1 7 0 R >> >> /Annots [8 0 R] /Contents ${id} 0 R >>`),
    ...["0.33 0.39 0.77","0.04 0.55 0.45"].map((color,i)=>{
      const content=`${color} rg 32 52 336 4 re f BT /F1 27 Tf 32 122 Td (Project review / 0${i+1}) Tj ET`;
      return `<< /Length ${content.length} >>\nstream\n${content}\nendstream`;
    }),
    "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
    "<< /Type /Annot /Subtype /Link /Rect [0 0 400 240] /A << /S /URI /URI (https://example.invalid/leak) >> >>"
  ];
  let pdf="%PDF-1.4\n",xref="xref\n0 9\n0000000000 65535 f \n";
  objects.forEach((obj,i)=>{
    xref+=String(pdf.length).padStart(10,"0")+" 00000 n \n";
    pdf+=`${i+1} 0 obj\n${obj}\nendobj\n`;
  });
  return Buffer.from(pdf+xref+`trailer\n<< /Size 9 /Root 1 0 R >>\nstartxref\n${pdf.length}\n%%EOF\n`);
}
function gallery(movie,dir,pixel) {
  const items=[],data=new Map(),ranges=[];
  function add(id,name,preview_kind,type,bytes) {
    data.set("files/"+id,{bytes,type});
    items.push({id,name,node_id:"mac",device_name:"Mac Studio",size_bytes:bytes.length,mime_type:type,preview_kind});
  }
  if(movie){
    const path=dir+"/clip.mp4";
    execFileSync("ffmpeg",["-loglevel","error","-f","lavfi","-i","testsrc2=size=640x360:rate=24","-t","38","-an","-c:v","libx264","-threads","2","-preset","ultrafast","-g","24","-movflags","+faststart",path]);
    add("clip","Motion study.mp4","video","video/mp4",require("node:fs").readFileSync(path));
  } else {
    add("doc","项目说明与发布检查清单 · Project review – weekly design feedback.md","markdown","text/plain",Buffer.from("# Project review\n\nA **short** summary.\n\n- Review the layout\n- Compare screenshots\n\n```js\nconst ready = true\n```\n![bad](/leak) [link](https://example.invalid/) <script>fetch('/leak')</script>"));
    add("png","Gradient.png","image","image/png",pixel);
    add("pdf","Project review.pdf","pdf","application/pdf",documentBytes());
    add("src","Diagram.svg","text","text/plain",Buffer.from('<svg onload="fetch(\'/leak\')">\n</svg>\n'+"0123456789 abcdef\n".repeat(60000)));
    add("zip","Archive.zip","none","application/zip",Buffer.from("zip"));
    add("expired","Archive notes.txt","text","text/plain",Buffer.from("no"));
  }
  function send(req,res,suffix,json){
    const resource=data.get(suffix);
    if(!resource || !req.url.endsWith("?preview=1")) return json({},400);
    if(suffix==="files/expired") return json({code:"ACCESS_REVOKED"},403);
    const {type,bytes}=resource;
    res.setHeader("Content-Type",type);
    res.setHeader("Cache-Control","private, no-store");
    res.setHeader("Content-Security-Policy","sandbox");
    res.setHeader("X-Content-Type-Options","nosniff");
    if(!req.headers.range){
      if(movie || type==="application/pdf")return json({},400);
      if(bytes.length>1048576)res.setHeader("X-Preview-Truncated","true");
      return res.end(bytes.subarray(0,1048576));
    }
    const match=/^bytes=(\d+)-(\d+)$/.exec(req.headers.range);
    const start=Number(match?.[1]),end=Number(match?.[2]);
    const status=!match||end>=bytes.length||start>end?416:206;
    ranges.push({start,end,status});
    if(status===416)return res.writeHead(416).end();
    res.writeHead(206,{"Accept-Ranges":"bytes","Content-Range":`bytes ${start}-${end}/${bytes.length}`,"Content-Length":end-start+1});
    res.on("close",()=>{if(!res.writableFinished)ranges.push({aborted:true});});
    setTimeout(()=>res.end(bytes.subarray(start,end+1)),movie?120:0);
  }
  return {items,send,ranges};
}
module.exports=gallery;
