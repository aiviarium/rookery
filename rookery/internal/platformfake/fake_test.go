package platformfake

import (
	"testing"

	"github.com/aiviarium/rookery/platform/api"
	"github.com/aiviarium/rookery/platform/api/apitest"
)

func TestConformance(t *testing.T) {
	apitest.Run(t, func(t *testing.T) func() api.Platform { return New().Open })
}
