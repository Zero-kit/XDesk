import { test } from "node:test";
import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { createInterface } from "node:readline";
import { receiveAccountKey,importEndpoint,openAnswer,sealOffer,parseInvitation } from "../src/lib/endpointKey.ts";
const fixture = "xdp1_AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8";
import { RelayKeys } from "../src/lib/secureRelay.ts";

test("WebCrypto interop with Go relay host", {timeout: 60000}, async t => {
  const proc = spawn("go", ["run", "./internal/relaywire/testdata/peer.go"], {cwd:"../server",stdio:["pipe","pipe","inherit"]});
  t.after(() => proc.kill());
  const lines = createInterface({input:proc.stdout})[Symbol.asyncIterator]();
  const read = async () => new Uint8Array(Buffer.from(JSON.parse((await lines.next()).value), "base64"));
  const send = data => proc.stdin.write(JSON.stringify(Buffer.from(data).toString("base64"))+"\n");
  const paired = await receiveAccountKey("interop", async public_key => {
    proc.stdin.write(JSON.stringify({ public_key }) + "\n");
    return JSON.parse((await lines.next()).value).sealed;
  });
  assert.equal(paired, fixture);
  const client = new RelayKeys();
  send(await client.hello());
  const key = await importEndpoint(paired);
  assert.equal(key.extractable,false);
  await client.accept(await read(),"interop",key);
  send(await client.seal(Uint8Array.of(1),0x67));
  assert.deepEqual(await client.open(await read(),true),Uint8Array.of(1));
  send(await client.seal(new TextEncoder().encode("\x03hello"),0x63));
  const reply = await read();
  assert.equal(new TextDecoder().decode(await client.open(reply,false)), "\x03reply");
  await assert.rejects(client.open(reply,false));
  const offer = await sealOffer(key,"interop",{type:"offer",sdp:"test"});
  proc.stdin.write(JSON.stringify(offer)+"\n");
  const answer = JSON.parse((await lines.next()).value);
  assert.deepEqual(await openAnswer(key,"interop",answer),{type:"answer",sdp:"paired"});
  await assert.rejects(openAnswer(key,"other",answer));
  await assert.rejects(openAnswer(key,"interop",offer));
  await assert.rejects(openAnswer(key,"interop",{type:"answer",sdp:"test"}));
});

test("pairing and tool context are mandatory before releasing relay data",async () => {
  for (const invalid of ["", "xdh1.test.test",fixture+"=",fixture.slice(0,-1)+"9"]) {
    assert.throws(() => importEndpoint(invalid));
  }
  assert.equal(parseInvitation("ABCDEFGHIJKLMNOPQRSTUVWXYZ"),null);
  const key = await importEndpoint(fixture);
  const wrong = await importEndpoint(fixture.replace("_A","_B"));
  for (const [peer,session] of [[wrong,"files/id"],[key,"terminal/id"]]) {
    const a = new RelayKeys(), b = new RelayKeys();
    const [ah,bh] = await Promise.all([a.hello(),b.hello()]);
    await a.accept(bh,"files/id",key,true);
    await b.accept(ah,session,peer);
    await assert.rejects(b.seal(Uint8Array.of(3,1),0x63));
    await assert.rejects(b.open(await a.seal(Uint8Array.of(1),0x67),true));
  }
});
