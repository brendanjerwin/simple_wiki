//revive:disable:dot-imports
package bootstrap_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"net/http"
	"net/http/httptest"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"connectrpc.com/vanguard/vanguardgrpc"
	"github.com/jcelliott/lumber"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	apiv1 "github.com/brendanjerwin/simple_wiki/gen/go/api/v1"
	"github.com/brendanjerwin/simple_wiki/gen/go/api/v1/apiv1connect"
	"github.com/brendanjerwin/simple_wiki/internal/bootstrap"
	"github.com/brendanjerwin/simple_wiki/internal/grpc/api/v1"
	"github.com/brendanjerwin/simple_wiki/server"
)

func makeConnectEnvelope(payload []byte) []byte {
	buf := make([]byte, 5+len(payload))
	buf[0] = 0
	binary.BigEndian.PutUint32(buf[1:5], uint32(len(payload)))
	copy(buf[5:], payload)
	return buf
}

func newH2CStreamClient(headerTimeout time.Duration) *http.Client {
	protocols := new(http.Protocols)
	protocols.SetUnencryptedHTTP2(true)
	return &http.Client{
		Transport: &http.Transport{
			Protocols:             protocols,
			ResponseHeaderTimeout: headerTimeout,
		},
	}
}

var _ = Describe("Server-streaming RPC immediate response headers", func() {
	var (
		serverURL  string
		dispatcher *server.ScheduledTurnDispatcher
	)

	BeforeEach(func() {
		logger := lumber.NewConsoleLogger(lumber.WARN)
		site, err := server.NewSite(GinkgoT().TempDir(), "home", 0, "secret", logger)
		Expect(err).NotTo(HaveOccurred())

		dispatcher = server.NewScheduledTurnDispatcher()

		apiSrv, err := v1.NewServer(
			v1.BuildInfo{Commit: "test", BuildTime: time.Now()},
			site,
			site.BleveIndexQueryer,
			site.FrontmatterIndexQueryer,
			logger,
			site,
		)
		Expect(err).NotTo(HaveOccurred())
		apiSrv = apiSrv.WithScheduledTurnDispatcher(dispatcher)

		connectServer := connect.NewServer()
		apiSrv.RegisterWithServer(vanguardgrpc.NewServiceRegistrar(connectServer))

		handler := bootstrap.BuildConnectHandler(connectServer, http.NotFoundHandler())
		protocols := new(http.Protocols)
		protocols.SetHTTP1(true)
		protocols.SetUnencryptedHTTP2(true)

		ts := httptest.NewUnstartedServer(handler)
		ts.Config.Protocols = protocols
		ts.Start()
		DeferCleanup(ts.Close)
		serverURL = ts.URL
	})

	When("probing SubscribeScheduledTurns over HTTP/2 with a framed Connect JSON request while idle", func() {
		var (
			statusCode  int
			contentType string
			protoMajor  int
			doErr       error
		)

		BeforeEach(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			DeferCleanup(cancel)

			req, err := http.NewRequestWithContext(
				ctx,
				http.MethodPost,
				serverURL+apiv1connect.ScheduledTurnServiceSubscribeScheduledTurnsProcedure,
				bytes.NewReader(makeConnectEnvelope([]byte("{}"))),
			)
			Expect(err).NotTo(HaveOccurred())
			req.Header.Set("Content-Type", "application/connect+json")
			req.Header.Set("Connect-Protocol-Version", "1")

			resp, err := newH2CStreamClient(time.Second).Do(req)
			doErr = err
			if resp != nil {
				statusCode = resp.StatusCode
				contentType = resp.Header.Get("Content-Type")
				protoMajor = resp.ProtoMajor
				_ = resp.Body.Close()
			}
		})

		It("should receive HTTP/2 200 response headers promptly without waiting for a message", func() {
			Expect(doErr).NotTo(HaveOccurred())
			Expect(statusCode).To(Equal(http.StatusOK))
			Expect(contentType).To(Equal("application/connect+json"))
			Expect(protoMajor).To(Equal(2))
		})
	})

	When("a Connect v2 client subscribes to SubscribeScheduledTurns while idle", func() {
		var (
			subscribeErr error
			receivedID   string
			recvErr      error
		)

		BeforeEach(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			DeferCleanup(cancel)

			client := apiv1connect.NewScheduledTurnServiceClient(
				connect.NewClient(connecthttp.NewTransport(newH2CStreamClient(time.Second), serverURL)),
			)
			stream, err := client.SubscribeScheduledTurns(ctx, &apiv1.SubscribeScheduledTurnsRequest{})
			subscribeErr = err
			if err != nil {
				return
			}
			DeferCleanup(func() { _ = stream.Close() })

			go func() {
				_, _ = dispatcher.Dispatch(&apiv1.ScheduledTurnRequest{
					RequestId: "turn-header-check",
					Page:      "home",
				})
			}()

			req, err := stream.Receive()
			recvErr = err
			if req != nil {
				receivedID = req.GetRequestId()
			}
		})

		It("should establish the stream promptly without waiting for a cron turn", func() {
			Expect(subscribeErr).NotTo(HaveOccurred())
		})

		It("should deliver dispatched scheduled turns on the established stream", func() {
			Expect(recvErr).NotTo(HaveOccurred())
			Expect(receivedID).To(Equal("turn-header-check"))
		})
	})
})
