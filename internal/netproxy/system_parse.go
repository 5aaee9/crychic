// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package netproxy

import (
	"net"
	"strconv"
	"strings"

	"crychic/internal/config"
)

func endpoint(scheme, host, port string) string {
	n, err := strconv.Atoi(port)
	if host == "" || err != nil || n < 1 || n > 65535 {
		return ""
	}
	return scheme + "://" + net.JoinHostPort(strings.Trim(host, "[]"), port)
}

func parseGNOME(raw string) SystemProxy {
	values := map[string]string{}
	for line := range strings.SplitSeq(raw, "\n") {
		schema, rest, _ := strings.Cut(line, " ")
		key, value, _ := strings.Cut(rest, " ")
		values[strings.TrimPrefix(schema, "org.gnome.system.proxy")+"."+key] = strings.Trim(value, "'")
	}
	if values[".mode"] == "auto" {
		return SystemProxy{PAC: true, PACURL: values[".autoconfig-url"]}
	}
	if values[".mode"] != "manual" {
		return SystemProxy{}
	}
	get := func(kind, scheme string) string {
		return endpoint(scheme, values["."+kind+".host"], values["."+kind+".port"])
	}
	c := SystemProxy{HTTP: get("http", "http"), HTTPS: get("https", "http"), All: get("socks", "socks5")}
	if values[".use-same-proxy"] == "true" {
		c.HTTPS = c.HTTP
	}
	if v := values[".ignore-hosts"]; v != "@as []" {
		c.Bypass = config.ParseBypassList(strings.ReplaceAll(strings.Trim(v, "[]"), "'", ""))
	}
	return c
}

func socksURL(raw string) string {
	raw = strings.TrimPrefix(raw, "socks://")
	if raw != "" && !strings.Contains(raw, "://") {
		return "socks5://" + raw
	}
	return raw
}

func parseKDE(raw string) SystemProxy {
	v := map[string]string{}
	active := false
	for line := range strings.SplitSeq(raw, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") {
			active = line == "[Proxy Settings]"
		} else if active {
			k, val, _ := strings.Cut(line, "=")
			v[k] = val
		}
	}
	switch v["ProxyType"] {
	case "2", "3":
		return SystemProxy{PAC: true, PACURL: v["Proxy Config Script"]}
	case "1":
	default:
		return SystemProxy{}
	}
	get := func(key string) string { return strings.Replace(v[key], " ", ":", 1) }
	return SystemProxy{HTTP: get("httpProxy"), HTTPS: get("httpsProxy"), All: socksURL(get("socksProxy")), Bypass: config.ParseBypassList(v["NoProxyFor"])}
}

func parseScutil(raw string) SystemProxy {
	v := map[string]string{}
	var bypass []string
	exceptions := false
	for line := range strings.SplitSeq(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "}" {
			exceptions = false
			continue
		}
		k, val, ok := strings.Cut(line, " : ")
		if !ok {
			continue
		}
		if k == "ExceptionsList" {
			exceptions = true
		} else if exceptions {
			bypass = append(bypass, val)
		} else {
			v[k] = val
		}
	}
	get := func(key, scheme string) string {
		if v[key+"Enable"] != "1" {
			return ""
		}
		return endpoint(scheme, v[key+"Proxy"], v[key+"Port"])
	}
	return SystemProxy{HTTP: get("HTTP", "http"), HTTPS: get("HTTPS", "http"), All: get("SOCKS", "socks5"), Bypass: bypass, PAC: v["ProxyAutoConfigEnable"] == "1" || v["ProxyAutoDiscoveryEnable"] == "1", PACURL: v["ProxyAutoConfigURLString"]}
}

func parseWindows(enabled bool, server, override, pac string) SystemProxy {
	c := SystemProxy{PAC: pac != "", PACURL: pac}
	if !enabled {
		return c
	}
	c.Bypass = config.ParseBypassList(override)
	for _, item := range strings.Split(server, ";") {
		k, val, ok := strings.Cut(strings.TrimSpace(item), "=")
		if !ok {
			c.All = k
			continue
		}
		switch strings.ToLower(k) {
		case "http":
			c.HTTP = val
		case "https":
			c.HTTPS = val
		case "socks":
			c.All = socksURL(val)
		}
	}
	return c
}
