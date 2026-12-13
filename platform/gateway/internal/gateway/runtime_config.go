package gateway

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/antu58/paico/platform/gateway/internal/config"
)

func (g *Gateway) loadRuntimeContract() error {
	path := strings.TrimSpace(g.config.RuntimeContract.File)
	if path == "" {
		return nil
	}
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	limit := g.config.RuntimeContract.MaxBytes
	payload, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return err
	}
	if int64(len(payload)) > limit {
		return fmt.Errorf("runtime contract exceeds %d bytes", limit)
	}
	runtime, err := decodeRuntimeConfig(payload)
	if err != nil {
		return err
	}
	if err := g.applyRuntimeConfig(runtime); err != nil {
		return err
	}
	g.logger.Info("runtime contract activated", "version", runtime.Version, "gateway_group", runtime.GatewayGroup, "file", path)
	return nil
}

func decodeRuntimeConfig(payload []byte) (config.RuntimeConfig, error) {
	var runtime config.RuntimeConfig
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&runtime); err != nil {
		return config.RuntimeConfig{}, err
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return config.RuntimeConfig{}, errors.New("runtime contract must contain one JSON object")
	}
	return runtime, nil
}

func (g *Gateway) applyRuntimeConfig(runtime config.RuntimeConfig) error {
	if runtime.Version < 1 {
		return errors.New("runtime contract version must be positive")
	}
	expectedGatewayGroup := g.config.RuntimeGatewayGroup()
	if runtime.GatewayGroup != expectedGatewayGroup {
		return fmt.Errorf("runtime contract gateway group %q does not match %q", runtime.GatewayGroup, expectedGatewayGroup)
	}
	for index, route := range runtime.Routes {
		if len(route.AllowedUpstreamCIDRs) == 0 && len(route.AllowedUpstreamDNSSuffixes) == 0 {
			return fmt.Errorf("runtime route %d for service %q is missing its deployment target upstream policy", index, route.Service)
		}
	}
	candidate := g.config
	candidate.SystemRoutes = append(append([]config.RouteConfig(nil), g.config.SystemRoutes...), materializeBusinessRoutes(runtime.Routes)...)
	if err := candidate.ApplyDefaultsAndValidate(); err != nil {
		return err
	}
	routes, err := newRouter(candidate)
	if err != nil {
		return err
	}
	if routerHasContractOperations(routes) && !g.identity.ResourceServerCredentialsConfigured() {
		return errors.New("identity resource-server credentials are required before activating OpenAPI operation routes")
	}
	for _, route := range routes.routes {
		route.proxy = newReverseProxy(route, candidate.RouteForwardsAccessKey(route.config), g.backendRootCAs, candidate.Server.UpstreamResponseHeaderTimeout.Value(), g.logger)
	}
	g.router.Store(routes)
	g.runtimeVersion.Store(runtime.Version)
	return nil
}

func materializeBusinessRoutes(routes []config.BusinessRouteConfig) []config.RouteConfig {
	result := make([]config.RouteConfig, 0, len(routes))
	forwardAccessKey := false
	for _, route := range routes {
		result = append(result, config.RouteConfig{
			Service: route.Service, Hosts: append([]string(nil), route.Hosts...), PathPrefix: route.PathPrefix,
			StripPrefix: route.StripPrefix, Upstreams: append([]string(nil), route.Upstreams...),
			PreserveHost: route.PreserveHost, AuthMode: config.AuthRequired,
			ForwardAccessKey: &forwardAccessKey, ResourceURI: route.ResourceURI,
			Operations:                 append([]config.OperationConfig(nil), route.Operations...),
			AllowedUpstreamCIDRs:       append([]string(nil), route.AllowedUpstreamCIDRs...),
			AllowedUpstreamDNSSuffixes: append([]string(nil), route.AllowedUpstreamDNSSuffixes...),
		})
	}
	return result
}
