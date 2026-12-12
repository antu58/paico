const { test } = require("node:test");
const assert = require("node:assert/strict");
const { execFileSync } = require("node:child_process");
const { mkdtempSync, readFileSync, rmSync } = require("node:fs");
const { tmpdir } = require("node:os");
const { join } = require("node:path");
const { writeAppInfoPlistLocalizations } = require("../scripts/mac-info-plist.cjs");

const permissionKeys = [
  "NSDesktopFolderUsageDescription",
  "NSDocumentsFolderUsageDescription",
  "NSDownloadsFolderUsageDescription",
  "NSRemovableVolumesUsageDescription",
  "NSNetworkVolumesUsageDescription",
];

test("macOS folder permission descriptions have Chinese defaults and all supported localizations", (t) => {
  const contents = mkdtempSync(join(tmpdir(), "skiff-mac-info-plist-"));
  t.after(() => rmSync(contents, { recursive: true, force: true }));
  const plist = join(contents, "Info.plist");
  const resources = join(contents, "Resources");
  const mac = process.platform === "darwin";
  const plutil = (...args) => execFileSync("/usr/bin/plutil", args, { encoding: "utf8" });
  if (mac) plutil("-create", "xml1", plist);
  const defaults = {};
  writeAppInfoPlistLocalizations(plist, resources, "派派协作", "PaiCo", (file, key, value) => {
    assert.equal(file, plist);
    assert.ok(!(key in defaults), `duplicate Info.plist key: ${key}`);
    defaults[key] = value;
    if (mac) plutil("-replace", key, "-string", value, file);
  });
  assert.deepEqual(Object.keys(defaults).sort(), [...permissionKeys].sort());
  if (mac) assert.deepEqual(JSON.parse(plutil("-convert", "json", "-o", "-", plist)), defaults);
  const locales = [
    ["zh-Hans", "派派协作", /你授权的本地目录任务/],
    ["zh-Hant", "派派协作", /你授權的本機目錄任務/],
    ["en", "PaiCo", /local folder tasks you authorize/],
  ];
  for (const [locale, name, authorizedTask] of locales) {
    const file = join(resources, locale + ".lproj", "InfoPlist.strings");
    const values = {};
    for (const line of readFileSync(file, "utf8").trim().split("\n")) {
      const match = /^"([^"]+)" = ("(?:[^"\\]|\\.)*");$/.exec(line);
      assert.ok(match, `invalid InfoPlist.strings line: ${line}`);
      assert.ok(!(match[1] in values), `duplicate localized key: ${match[1]}`);
      values[match[1]] = JSON.parse(match[2]);
    }
    assert.deepEqual(Object.keys(values).sort(), ["CFBundleDisplayName", "CFBundleName", ...permissionKeys].sort());
    assert.equal(values.CFBundleDisplayName, name);
    assert.equal(values.CFBundleName, name);
    const descriptions = permissionKeys.map((key) => values[key]);
    assert.equal(new Set(descriptions).size, permissionKeys.length);
    for (const description of descriptions) assert.match(description, authorizedTask);
    if (locale === "zh-Hans") {
      for (const key of permissionKeys) assert.equal(values[key], defaults[key]);
    }
    if (mac) assert.deepEqual(JSON.parse(plutil("-convert", "json", "-o", "-", file)), values);
  }
});
