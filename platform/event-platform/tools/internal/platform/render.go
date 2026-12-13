package platform

import (
	"bytes"
	"encoding/json"
	"fmt"
)

// Render contains only broker configuration. Business payload schemas stay in
// their publishing/consuming services and are never compiled into this tool.
func Render(m Manifest, getenv func(string) string) ([]byte, error) {
	if err := m.Validate(); err != nil {
		return nil, err
	}
	user := func(p Principal, publish, subscribe []string) (map[string]any, error) {
		password := getenv(p.PasswordEnv)
		if len(password) < 16 {
			return nil, fmt.Errorf("credential %s must contain at least 16 bytes", p.PasswordEnv)
		}
		return map[string]any{"user": p.Name, "password": password, "permissions": map[string]any{"publish": map[string]any{"allow": publish}, "subscribe": map[string]any{"allow": subscribe}}}, nil
	}
	admin, err := user(m.Admin, []string{"$JS.API.>"}, []string{"_INBOX." + m.Admin.Name + ".>"})
	if err != nil {
		return nil, err
	}
	users := []map[string]any{admin}
	for _, s := range m.Services {
		publish := append([]string{}, s.Publish...)
		for _, c := range s.Consume {
			publish = append(publish, "$JS.API.CONSUMER.INFO."+c.Stream+"."+c.Name, "$JS.API.CONSUMER.MSG.NEXT."+c.Stream+"."+c.Name, "$JS.ACK."+c.Stream+"."+c.Name+".>")
		}
		u, e := user(s.Principal, publish, []string{"_INBOX." + s.Name + ".>"})
		if e != nil {
			return nil, e
		}
		users = append(users, u)
	}
	config := map[string]any{"port": m.Port, "http_port": m.MonitorPort, "jetstream": map[string]any{"store_dir": m.StoreDir, "max_file_store": m.MaxFileBytes, "max_memory_store": m.MaxMemoryBytes}, "authorization": map[string]any{"users": users}}
	if m.TLS != nil {
		config["tls"] = m.TLS
	}
	var encoded bytes.Buffer
	encoder := json.NewEncoder(&encoded)
	encoder.SetEscapeHTML(false) // NATS config syntax does not accept JSON \u escapes.
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(config); err != nil {
		return nil, err
	}
	return encoded.Bytes(), nil
}
