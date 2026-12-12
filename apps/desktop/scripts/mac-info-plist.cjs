const { mkdirSync, writeFileSync } = require("node:fs");
const { join } = require("node:path");

// macOS uses the default descriptions in Info.plist and picks the matching
// InfoPlist.strings when the system language is supported.
const folderUsageDescriptions = {
  "zh-Hans": {
    NSDesktopFolderUsageDescription: "需要访问桌面，以完成你授权的本地目录任务。",
    NSDocumentsFolderUsageDescription: "需要访问文稿，以完成你授权的本地目录任务。",
    NSDownloadsFolderUsageDescription: "需要访问下载文件夹，以完成你授权的本地目录任务。",
    NSRemovableVolumesUsageDescription: "需要访问外置存储设备，以完成你授权的本地目录任务。",
    NSNetworkVolumesUsageDescription: "需要访问网络共享目录，以完成你授权的本地目录任务。",
  },
  "zh-Hant": {
    NSDesktopFolderUsageDescription: "需要取用桌面，以完成你授權的本機目錄任務。",
    NSDocumentsFolderUsageDescription: "需要取用文件，以完成你授權的本機目錄任務。",
    NSDownloadsFolderUsageDescription: "需要取用下載項目資料夾，以完成你授權的本機目錄任務。",
    NSRemovableVolumesUsageDescription: "需要取用外接儲存裝置，以完成你授權的本機目錄任務。",
    NSNetworkVolumesUsageDescription: "需要取用網路共享目錄，以完成你授權的本機目錄任務。",
  },
  en: {
    NSDesktopFolderUsageDescription: "Access to your Desktop is needed for local folder tasks you authorize.",
    NSDocumentsFolderUsageDescription: "Access to your Documents is needed for local folder tasks you authorize.",
    NSDownloadsFolderUsageDescription: "Access to your Downloads folder is needed for local folder tasks you authorize.",
    NSRemovableVolumesUsageDescription: "Access to external storage is needed for local folder tasks you authorize.",
    NSNetworkVolumesUsageDescription: "Access to network shares is needed for local folder tasks you authorize.",
  },
};

function writeAppInfoPlistLocalizations(plist, resources, chineseName, englishName, set) {
  for (const [key, value] of Object.entries(folderUsageDescriptions["zh-Hans"])) {
    set(plist, key, value);
  }
  for (const [locale, name] of [["zh-Hans", chineseName], ["zh-Hant", chineseName], ["en", englishName]]) {
    const lproj = join(resources, locale + ".lproj");
    mkdirSync(lproj, { recursive: true });
    const values = { CFBundleDisplayName: name, CFBundleName: name, ...folderUsageDescriptions[locale] };
    writeFileSync(join(lproj, "InfoPlist.strings"),
      Object.entries(values).map(([key, value]) => `${JSON.stringify(key)} = ${JSON.stringify(value)};\n`).join(""));
  }
}

module.exports = { writeAppInfoPlistLocalizations };
