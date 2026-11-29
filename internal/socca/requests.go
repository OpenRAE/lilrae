package socca

import (
	"maps"
	"net/netip"
	"slices"
	"strings"

	"github.com/OpenRAE/lilrae/internal/certverify"
	"github.com/OpenRAE/lilrae/internal/securefile"
)

// Request describes a service and any HTTPS hosts supplied by the admitted plan.
type Request struct {
	Service string
	Hosts   []string
}

// Requests derives the requested service set from admitted SOC output paths.
// A root-only bundle has no service requests. Every service gets a PEM pair.
func Requests(outputs []string, authoredHosts map[string][]string) ([]Request, error) {
	seen := make(map[string]bool, len(outputs))
	services := make(map[string]Request)
	for _, output := range outputs {
		if err := securefile.CheckPath(output); err != nil || seen[output] {
			return nil, ErrRequest
		}
		seen[output] = true
		service, filename, leaf := strings.Cut(output, "/")
		if !leaf {
			if output != caCertFile && output != caKeyFile {
				return nil, ErrRequest
			}
			continue
		}
		if filename != serviceCertFile && filename != serviceKeyFile {
			return nil, ErrRequest
		}
		services[service] = Request{Service: service, Hosts: slices.Clone(authoredHosts[service])}
	}
	requests := slices.AppendSeq(make([]Request, 0, len(services)), maps.Values(services))
	slices.SortFunc(requests, func(a, b Request) int { return strings.Compare(a.Service, b.Service) })
	if _, err := prepare(requests); err != nil {
		return nil, err
	}
	return requests, nil
}

type servicePlan struct {
	service string
	names   certverify.Names
}

func prepare(requests []Request) ([]servicePlan, error) {
	result := make([]servicePlan, 0, len(requests))
	seen := make(map[string]bool, len(requests))
	for _, request := range requests {
		service := strings.ToLower(request.Service)
		if !serviceName(request.Service) || seen[service] {
			return nil, ErrRequest
		}
		seen[service] = true
		names, err := serviceNames(request)
		if err != nil {
			return nil, err
		}
		result = append(result, servicePlan{service: request.Service, names: names})
	}
	return result, nil
}

func serviceName(name string) bool {
	return len(name) <= 59 && securefile.CheckPath(name) == nil &&
		!strings.EqualFold(name, caCertFile) && !strings.EqualFold(name, caKeyFile) &&
		!strings.ContainsAny(name, "/*") && validDNS(name)
}

func serviceNames(request Request) (certverify.Names, error) {
	var names certverify.Names
	hosts := []string{request.Service, "localhost", "127.0.0.1"}
	hosts = append(hosts, slices.Compact(slices.Sorted(slices.Values(request.Hosts)))...)
	var size int
	for _, host := range hosts {
		size += len(host)
		if size > maxSANText {
			return certverify.Names{}, ErrRequest
		}
		if ip, err := netip.ParseAddr(host); err == nil && ip.Zone() == "" {
			if !slices.Contains(names.IP, ip.Unmap()) {
				names.IP = append(names.IP, ip.Unmap())
			}
			continue
		}
		if !validDNS(host) {
			return certverify.Names{}, ErrRequest
		}
		if !slices.Contains(names.DNS, host) {
			names.DNS = append(names.DNS, host)
		}
	}
	return names, nil
}

func validDNS(name string) bool {
	return name != "" && len(name) <= 253 && strings.IndexFunc(name, func(r rune) bool {
		return !strings.ContainsRune("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789.-_*", r)
	}) == -1
}
