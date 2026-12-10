//revive:disable:dot-imports
package bootstrap

import (
	"connectrpc.com/connect/v2/connecthttp"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("buildConnectMountOptions", func() {
	When("maxUploadSizeMB is zero", func() {
		var opts []connecthttp.Option

		BeforeEach(func() {
			opts = buildConnectMountOptions(0)
		})

		It("should return no options", func() {
			Expect(opts).To(BeEmpty())
		})
	})

	When("maxUploadSizeMB is greater than zero", func() {
		var opts []connecthttp.Option

		BeforeEach(func() {
			opts = buildConnectMountOptions(10)
		})

		It("should return one option (WithReadMaxBytes)", func() {
			Expect(opts).To(HaveLen(1))
		})
	})
})
