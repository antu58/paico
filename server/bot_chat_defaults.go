package main

import "net/http"

func (a *app) botChatDefaults(w http.ResponseWriter, r *http.Request) {
	fail(409, "CHAT_DEFAULTS_PLATFORM_MANAGED: 对话引擎与模型已由平台管理控制台统一配置")
}
