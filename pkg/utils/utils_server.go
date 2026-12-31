package utils

import (
	"net"
	"strconv"
	"strings"
)

const (
	defaultMessageGatewayName = "lark_msg_gateway_server"
	defaultMessageGatewayID   = 1
	defaultMessageGatewayPort = 7301
)

// ParseMessageGateway returns the default gateway for malformed configuration.
func ParseMessageGateway(value string) (server string, serverID int64, port int) {
	parts := strings.Split(value, ":")
	if len(parts) == 3 && strings.TrimSpace(parts[0]) != "" {
		id, idErr := strconv.ParseInt(parts[1], 10, 64)
		port, portErr := strconv.ParseUint(strings.TrimPrefix(parts[2], "+"), 10, 16)
		if idErr == nil && portErr == nil && id > 0 && port > 0 {
			return strings.TrimSpace(parts[0]), id, int(port)
		}
	}
	return defaultMessageGatewayName, defaultMessageGatewayID, defaultMessageGatewayPort
}

// ParseDiscoveryKey extracts the service name and port from a discovery key.
func ParseDiscoveryKey(key string) (name, port string) {
	_, rest, ok := strings.Cut(key, "///")
	if !ok {
		return "", ""
	}
	name, address, ok := strings.Cut(rest, "/")
	if !ok || name == "" {
		return "", ""
	}
	_, port, err := net.SplitHostPort(address)
	if err != nil {
		return "", ""
	}
	return name, port
}
