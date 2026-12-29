import { test } from "node:test";
import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { createInterface } from "node:readline";
import { RelayKeys } from "../src/lib/secureRelay.ts";

test("WebCrypto interop with Go relay host", {timeout: 60000}, async t => {
  const proc = spawn("go", ["run", "./internal/relaywire/testdata/peer.go"], {cwd:"../server",stdio:["pipe","pipe","inherit"]});
  t.after(() => proc.kill());
  const lines = createInterface({input:proc.stdout})[Symbol.asyncIterator]();
  const read = async () => new Uint8Array(Buffer.from(JSON.parse((await lines.next()).value), "base64"));
  const send = data => proc.stdin.write(JSON.stringify(Buffer.from(data).toString("base64"))+"\n");
  const client = new RelayKeys();
  send(await client.hello());
  await client.accept(await read(),"interop");
  send(await client.seal(Uint8Array.of(1),0x67));
  assert.deepEqual(await client.open(await read(),true),Uint8Array.of(1));
  send(await client.seal(new TextEncoder().encode("\x03hello"),0x63));
  const reply = await read();
  assert.equal(new TextDecoder().decode(await client.open(reply,false)), "\x03reply");
  await assert.rejects(client.open(reply,false));
});
