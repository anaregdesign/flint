import test from "node:test";
import assert from "node:assert/strict";
import { generateKeyPairSync, createHash, sign } from "node:crypto";
import { discover, protect } from "./dist/index.js";

test("OIDC login checks nonce, PKCE, signature and subsequent revocation", async t => {
  const issuer = "https://id.example", callback="https://app.example/cb";
  const {publicKey,privateKey} = generateKeyPairSync("rsa",{ modulusLength:2048 });
  const hash = value => createHash("sha256").update(value).digest();
  const enc = obj => Buffer.from(JSON.stringify(obj)).toString("base64url");
  let params,live=true,calls=0;
  t.mock.method(globalThis,"fetch",async (input,opts)=>{
    switch (new URL(input).pathname) {
      case "/.well-known/openid-configuration": return Response.json({issuer,
        authorization_endpoint: issuer+"/authorize",token_endpoint: issuer+"/token",userinfo_endpoint: issuer+"/userinfo",
        jwks_uri: issuer+"/jwks", introspection_endpoint:issuer+"/introspect",end_session_endpoint:issuer+"/end_session"});
      case "/jwks": return Response.json({keys:[{...publicKey.export({format:"jwk"}),kid:"1",alg:"RS256"}]});
      case "/token": {
        const verifier=new URLSearchParams(opts.body).get("code_verifier");
        assert.equal(hash(verifier).toString("base64url"),params.get("code_challenge"));
        const now=Math.floor(Date.now()/1000);
        const body=enc({alg:"RS256",kid:"1"})+"."+enc({iss:issuer,sub:"test",aud:"app",iat:now,exp:now+90,
          nonce:params.get("nonce"),auth_time:now,at_hash:hash("access").subarray(0,16).toString("base64url")});
        return Response.json({access_token:"access",expires_in:120, token_type:"Bearer",
          id_token:body+"."+sign("RSA-SHA256",Buffer.from(body),privateKey).toString("base64url")});
      }
      case "/userinfo": calls++; return live ? Response.json({sub:"test"}) : new Response(null,{status:401});
      case "/introspect":return Response.json({iss:issuer,sub:"test",client_id:"app",active:true,recovery_locked:true});
      default:throw Error("unexpected endpoint");
    }
  });
  const client=await discover(issuer,"app","secret",callback);
  const now=Math.floor(Date.now()/1000);
  function notice(typ,fields) {
    const body=enc({alg:"RS256",kid:"1",typ})+"."+enc({iss:issuer,sub:"test",aud:"app",iat:now,jti:"event",...fields});
    return body+"."+sign("RSA-SHA256",Buffer.from(body),privateKey).toString("base64url");
  }
  const out={exp:now+180,events:{"http://schemas.openid.net/event/backchannel-logout":{}}};
  const change={toe:now-15,events:{[issuer+"/events/account.deleted"]:{}}};
  assert.equal((await client.verifyEvent(notice("logout+jwt",out))).kind,"logout");
  assert.equal((await client.verifyEvent(notice("secevent+jwt",change))).kind,"account.deleted");
  await assert.rejects(client.verifyEvent(notice("logout+jwt",change)));
  await assert.rejects(client.verifyEvent(notice("logout+jwt",{...out,nonce:"not-allowed"})));
  await assert.rejects(client.verifyEvent(notice("secevent+jwt",{...change,aud:"wrong"})));
  const pending=await client.start(true);
  params=pending.url.searchParams;
  assert.equal(params.get("max_age"),"0");
  const url=new URL(callback+"?code=c&state="+params.get("state"));
  const session=await pending.complete(url);
  await assert.rejects(pending.complete(url));
  assert.equal((await session.authorize(false)).subject,"test");
  assert.equal(calls,1);
  await session.requireProtection();
  const link=await client.startLink("member");
  params=link.url.searchParams;
  assert.equal(params.get("prompt"), "login");
  const response=new URL(callback+"?code=x&state="+params.get("state"));
  let linked;
  await link.complete(response,"member",async (local,p)=>{ linked={local,...p}; });
  assert.deepEqual(linked,{local:"member",issuer,subject:"test"});
  await assert.rejects(link.complete(response,"member",async()=>assert.fail()));
  const abandoned=await client.startLink("member");
  await assert.rejects(abandoned.complete(response,"someone else",async()=>assert.fail()));
  await assert.rejects(client.startLink(""));
  live=false;
  const handler=protect(async()=>session,async()=>new Response());
  assert.equal((await handler(new Request(callback,{method:"POST"}))).status,401);
  live=true;
  await assert.rejects(session.authorize(false));
  assert.equal(client.logout(callback,"s").pathname,"/end_session");
});
