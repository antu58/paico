package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
)

// A worker never gets the Pai's HTTP capability. Its private stdio MCP
// exposes only the existing device instructions, not arbitrary file reads,
// supervisor APIs, memory writes or dispatch. The sandbox image has Node;
// standalone desktops without it still receive the same rules in the prompt.
const workerMCP = `const rules = require('node:fs').readFileSync(__dirname+'/rules.txt','utf8');
require('node:readline').createInterface({input:process.stdin}).on('line',line=>{
  if(line.length>65536)return;
  let r;try{r=JSON.parse(line)}catch{return}
  if(r?.id==null)return;
  let result;
  if(r.method==='initialize')result={protocolVersion:'2025-03-26',capabilities:{tools:{}},serverInfo:{name:'skiff',version:'1'}};
  if(r.method==='ping')result={};
  if(r.method==='tools/list')result={tools:[{name:'read_device_rules',description:'Read the assigned device rules.',inputSchema:{type:'object',properties:{},additionalProperties:false}}]};
  if(r.method==='tools/call'&&r.params?.name==='read_device_rules')result={content:[{type:'text',text:rules}]};
  console.log(JSON.stringify({jsonrpc:'2.0',id:r.id,...(result?{result}:{error:{code:-32601,message:'Unknown method'}})}));
});`

var workerMCPPath = map[string]string{"copilot": ".copilot/mcp-config.json", "cursor": ".cursor/mcp.json", "kimi": ".kimi/mcp.json"}

func installWorkerMCP(home, engine string, container, cloud bool) error {
	node, err := exec.LookPath("node")
	script := filepath.Join(home, ".paico", "mcp.cjs")
	arg := script
	if container {
		node = "/usr/local/bin/node"
		arg = containerHome + "/.paico/mcp.cjs"
	} else if err != nil || !filepath.IsAbs(node) {
		return nil
	}
	rules := routerRules
	if cloud {
		rules = cloudRouterRules
	}
	if err := writePrivateFile(home, script, []byte(workerMCP)); err != nil {
		return err
	}
	if err := writePrivateFile(home, filepath.Join(home, ".paico", "rules.txt"), []byte(rules)); err != nil {
		return err
	}
	server := map[string]any{"command": node, "args": []string{arg}}
	if engine == "copilot" {
		server["type"] = "local"
		server["tools"] = []string{"read_device_rules"}
	}
	data, err := json.Marshal(map[string]any{"mcpServers": map[string]any{"skiff": server}})
	if err != nil {
		return err
	}
	return writePrivateFile(home, filepath.Join(home, workerMCPPath[engine]), data)
}

func localAccountHome(c config, id, engine string) (string, error) {
	parent, err := privateStatePath(c.StateDir, workerSessionDir(c, id), true)
	if err != nil {
		return "", err
	}
	if err = ensureRouterDirectory(parent); err != nil {
		return "", err
	}
	home := filepath.Join(parent, "home")
	if err = ensureRouterDirectory(home); err != nil {
		return "", err
	}
	src, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	if err = removeProfile(parent, engine); err != nil {
		return "", err
	}
	return home, copyCLIProfile(src, home, engine)
}
