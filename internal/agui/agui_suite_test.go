package agui_test

import (
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

func TestInternalAGUI(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "Internal AG-UI Endpoint Suite")
}
