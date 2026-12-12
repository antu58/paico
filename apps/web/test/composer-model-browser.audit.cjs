// Chat composer and device model regression share the full Chrome matrix.
process.env.SKIFF_QA_TARGET ||= "chrome";
require("./session-switch-browser.audit.cjs");
