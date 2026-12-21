package svc

import "github.com/sscodeai/zero-anything/services/logistics/internal/config"

// ServiceContext holds what the merged service needs. There is deliberately no
// HTTP client for the quote service: that dependency stopped existing when the
// two services were merged.
type ServiceContext struct {
	Config config.Config
}

// NewServiceContext constructs the service context from the loaded configuration.
func NewServiceContext(c config.Config) *ServiceContext {
	return &ServiceContext{Config: c}
}
