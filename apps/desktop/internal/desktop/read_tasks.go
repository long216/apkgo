package desktop

import (
	"fmt"
	"strings"
)

func readRequestFor(profileID, pkg string, stores []string) (PublishRequest, error) {
	if strings.TrimSpace(pkg) == "" || strings.ContainsAny(pkg, " \n\r\t") {
		return PublishRequest{}, fmt.Errorf("请填写有效包名")
	}
	bindings := map[string]string{}
	for _, name := range stores {
		bindings[name] = "domestic"
	}
	return PublishRequest{ProfileID: profileID, Packages: map[string]PackageInput{"domestic": {PackageName: pkg}}, Bindings: bindings, Stores: stores, TimeoutSeconds: 600}, nil
}
func (s *Service) StartListing(profileID, pkg string, stores []string) (string, error) {
	req, err := readRequestFor(profileID, pkg, stores)
	if err != nil {
		return "", err
	}
	return s.start(req, "", "listing")
}
