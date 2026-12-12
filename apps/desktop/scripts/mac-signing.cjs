// Select an actual valid codesigning identity by fingerprint, never by an
// ambiguous display name or by the order returned by the login keychain.
const { execFileSync } = require("node:child_process");

function parseSigningIdentities(output) {
  const identities = [];
  for (const line of output.split(/\r?\n/)) {
    const match = /^\s*\d+\)\s+([a-fA-F0-9]{40})\s+"([^"]+)"\s*$/.exec(line);
    if (match) identities.push({ hash: match[1].toUpperCase(), name: match[2] });
  }
  return identities.sort((a, b) => a.hash.localeCompare(b.hash, "en"));
}

function selectSigningIdentity(output, requested) {
  const identities = parseSigningIdentities(output);
  const override = requested?.trim();
  if (override === "-") return { hash: "-", name: "ad-hoc (explicit)" };
  if (override) {
    const matches = identities.filter((i) =>
      i.hash === override.toUpperCase() || i.name === override);
    if (matches.length !== 1)
      throw Error("SKIFF_MAC_SIGN_IDENTITY 未唯一匹配有效签名证书，请使用 40 位 SHA-1 指纹。");
    return matches[0];
  }
  return identities.find((i) => i.name.startsWith("Developer ID Application:")) ||
    identities.find((i) => i.name.startsWith("Apple Development:")) ||
    identities[0] || { hash: "-", name: "ad-hoc (no valid certificate)" };
}

function findSigningIdentity(requested = process.env.SKIFF_MAC_SIGN_IDENTITY) {
  if (requested?.trim() === "-") return selectSigningIdentity("", "-");
  const output = execFileSync("/usr/bin/security", ["find-identity", "-v", "-p", "codesigning"], {
    encoding: "utf8",
  });
  return selectSigningIdentity(output, requested);
}

module.exports = { parseSigningIdentities, selectSigningIdentity, findSigningIdentity };
