package main

import (
	"fmt"
	"regexp"
	"strconv"
	"time"
)

func newAPI(p prometheus) (*api, error) {
	ns := env("NAMESPACE_REGEX", ".*")
	device := env("NETWORK_DEVICE_REGEX", "(eth|en|eno|ens|enp|wlan|wlp).*")
	for _, pattern := range []string{ns, device} {
		if _, err := regexp.Compile(pattern); err != nil {
			return nil, err
		}
	}

	// failed exporters shouldn't leave the last sample looking like the current one
	node := ` and on(instance) ((up{job="node"} == 1) and (timestamp(up{job="node"}) > time() - 90))`
	disk := `node_filesystem_%s_bytes{job="node",mountpoint=` + strconv.Quote(env("DISK_MOUNTPOINT", "/")) + `,fstype!~"tmpfs|overlay|squashfs|ramfs"}`
	return &api{prom: p, namespaces: ns, tokens: requestBurst, lastToken: time.Now(), metrics: map[string]string{
		"cpuPercent":                    `100 * (1 - avg(rate(node_cpu_seconds_total{job="node",mode="idle"}[5m])` + node + `))`,
		"memoryPercent":                 `100 * (1 - sum(node_memory_MemAvailable_bytes{job="node"}` + node + `) / sum(node_memory_MemTotal_bytes{job="node"}` + node + `))`,
		"diskPercent":                   `100 * (1 - sum(` + fmt.Sprintf(disk, "avail") + node + `) / sum(` + fmt.Sprintf(disk, "size") + node + `))`,
		"networkReceiveBytesPerSecond":  `sum(rate(node_network_receive_bytes_total{job="node",device=~` + strconv.Quote(device) + `}[5m])` + node + `)`,
		"networkTransmitBytesPerSecond": `sum(rate(node_network_transmit_bytes_total{job="node",device=~` + strconv.Quote(device) + `}[5m])` + node + `)`,
	}}, nil
}

func allPresent(metrics map[string]*float64) bool {
	for _, v := range metrics {
		if v == nil {
			return false
		}
	}
	return true
}
