const {test} = require("node:test");
const assert = require("node:assert/strict");
const {loginLink} = require("../dist/login-link");

test("desktop invitation links carry a prefill only, never a supplied callback or server", () => {
  assert.equal(loginLink("skiff://login?invite=aBc%2023456&redirect_uri=https://other.invalid"), "#invite=ABC23456");
  for (const bad of ["skiff://login.other?invite=ABC23456", "skiff://guest@login?invite=ABC23456",
      "skiff://login/other?invite=ABC23456", "https://login/?invite=ABC23456",
      "skiff://login?pending_invite_ticket=fixture", "skiff://login?invite=a%26b"]) {
    assert.equal(loginLink(bad), undefined);
  }
});

test("only the active browser sign-in may return a grant to the renderer",()=> {
  const state = "paico-desktop." + "a".repeat(32);
  const callback = "skiff://callback?state=" + state;
  assert.equal(loginLink(callback + "&code=grant&extra=ignored", state), "?state=" + state + "&code=grant");
  assert.equal(loginLink(callback + "&error=denied", state), "?state=" + state + "&error=access_denied");
  assert.equal(loginLink(callback + "&code=grant", "other"), undefined);
  assert.equal(loginLink(callback + "&code=grant"), undefined);
  assert.equal(loginLink(callback + "#pending_invite_ticket=fixture", state), undefined);
});
