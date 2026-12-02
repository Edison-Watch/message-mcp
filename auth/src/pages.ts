// Two tiny pages: sign-in and consent. No framework, no external assets.
const shell = (title: string, body: string, script: string) => `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<meta name="referrer" content="no-referrer"><title>${title}</title>
<style>
:root{--bg:#000;--fg:#F9F9F9;--muted:#9BA4A6;--accent:#C3FFFD;color-scheme:dark}
*{box-sizing:border-box}body{margin:0;min-height:100vh;display:grid;place-items:center;background:var(--bg);color:var(--fg);font:16px/1.5 system-ui,sans-serif;padding:16px}
main{width:100%;max-width:360px;border:1px solid var(--accent);padding:28px}
h1{font-size:18px;margin:0 0 4px}p{color:var(--muted);margin:0 0 20px;font-size:14px}
label{display:block;font-size:13px;color:var(--muted);margin:12px 0 4px}
input{width:100%;padding:10px;background:#0b0b0b;border:1px solid #333;color:var(--fg);font:inherit}
input:focus{outline:none;border-color:var(--accent)}
button{margin-top:20px;width:100%;padding:11px;background:var(--accent);color:#000;border:0;font:600 15px system-ui;cursor:pointer}
button.secondary{background:transparent;color:var(--muted);border:1px solid #333;margin-top:8px}
ul{padding-left:18px;margin:0 0 8px;color:var(--fg);font-size:14px}.err{color:#ff8a8a;min-height:20px;font-size:14px;margin-top:12px}
code{color:var(--accent)}
</style></head><body><main>${body}<div class="err" id="err"></div></main>
<script>
const q = new URLSearchParams(location.search);
// Only the signed part of the query is sent back; the server verifies it.
function signedQuery(){ if(!q.has("sig")) return undefined; return location.search.slice(1); }
async function post(path, body){
  const r = await fetch("/api/auth"+path,{method:"POST",credentials:"same-origin",headers:{"content-type":"application/json",accept:"application/json"},body:JSON.stringify(body)});
  const data = await r.json().catch(()=>({}));
  if(!r.ok) throw new Error(data.message||data.error_description||data.error||("HTTP "+r.status));
  return data;
}
function go(data, fallback){ const u = data.url||data.uri||data.redirect_uri; if(u){ location.assign(u); } else { fallback(); } }
function fail(e){ document.getElementById("err").textContent = e.message; }
${script}
</script></body></html>`;

export const loginPage = shell("Sign in", `
<h1>message-mcp</h1><p>Sign in to let an app use your messages.</p>
<form id="f"><label for="email">Email</label><input id="email" type="email" autocomplete="username" required>
<label for="pw">Password</label><input id="pw" type="password" autocomplete="current-password" required>
<button>Sign in</button></form>`, `
document.getElementById("f").addEventListener("submit", async (e) => {
  e.preventDefault();
  try {
    const data = await post("/sign-in/email", { email: email.value, password: pw.value, oauth_query: signedQuery() });
    go(data, () => { document.querySelector("main").innerHTML = "<h1>Signed in</h1><p>You can close this tab.</p>"; });
  } catch (err) { fail(err); }
});`);

export const consentPage = shell("Allow access", `
<h1>Allow access?</h1><p id="who">An app wants to use message-mcp as you.</p>
<ul id="scopes"></ul><p>It will be able to read and send messages through the tools message-mcp exposes, subject to your policy.</p>
<button id="yes">Allow</button><button id="no" class="secondary">Deny</button>`, `
const client = q.get("client_id");
(q.get("scope")||"").split(" ").filter(Boolean).forEach(s => { const li=document.createElement("li"); li.textContent=s; scopes.appendChild(li); });
fetch("/api/auth/oauth2/public-client?client_id="+encodeURIComponent(client),{credentials:"same-origin"})
  .then(r=>r.ok?r.json():null).then(c=>{ if(c&&c.client_name){ who.textContent = c.client_name+" wants to use message-mcp as you."; } }).catch(()=>{});
async function decide(accept){ try { go(await post("/oauth2/consent",{accept, oauth_query: signedQuery()}), ()=>fail(new Error("no redirect returned"))); } catch(e){ fail(e); } }
yes.onclick=()=>decide(true); no.onclick=()=>decide(false);`);
