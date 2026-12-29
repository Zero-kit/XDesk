import test from "node:test";
import assert from "node:assert/strict";
import { passwordError } from "../src/lib/password.ts";

test("new passwords use Unicode code points and a UTF-8 byte ceiling", () => {
  assert.equal(passwordError("密码", false), null);
  for (const short of ["密码", "a".repeat(14), "😀".repeat(14)]) {
    assert.equal(passwordError(short, true), "passwordTooShort");
  }
  for (const valid of ["a".repeat(15), "😀".repeat(15), "界".repeat(24)]) {
    assert.equal(passwordError(valid, true), null);
  }
  assert.equal(passwordError("👨‍👩‍👧‍👦".repeat(3), true), "passwordTooLong");
});
