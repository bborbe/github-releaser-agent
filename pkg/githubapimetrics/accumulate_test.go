// Copyright (c) 2026 Benjamin Borbe All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package githubapimetrics_test

import (
	"context"
	"net/http"
	"net/http/httptest"

	"github.com/bborbe/github-releaser-agent/pkg/githubapimetrics"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/prometheus/client_golang/prometheus"
)

const pushgatewayMetrics = `# HELP github_api_calls_total Total GitHub API HTTP round trips
# TYPE github_api_calls_total counter
github_api_calls_total{agent="github-releaser-agent",bucket="core",cluster="nuke-prod",credential="3907226",instance="",job="agent_job_github_releaser_agent",outcome="success",service="github-releaser-agent",task_type="github-release"} 17
github_api_calls_total{agent="github-releaser-agent",bucket="core",cluster="nuke-prod",credential="3907226",instance="",job="agent_job_github_releaser_agent",outcome="error",service="github-releaser-agent",task_type="github-release"} 1
github_api_calls_total{agent="github-releaser-agent",bucket="core",cluster="nuke-prod",credential="3907226",instance="",job="agent_job_github_releaser_agent",outcome="success",service="github-releaser-agent",task_type="healthcheck"} 7
github_api_calls_total{agent="other-agent",bucket="core",cluster="nuke-prod",credential="999",instance="",job="agent_job_github_releaser_agent",outcome="success",service="github-releaser-agent",task_type="github-release"} 50
# HELP github_api_rate_limited_total Total GitHub API responses rejected by rate limiting
# TYPE github_api_rate_limited_total counter
github_api_rate_limited_total{agent="github-releaser-agent",bucket="core",class="unclassified",cluster="nuke-prod",credential="3907226",instance="",job="agent_job_github_releaser_agent",service="github-releaser-agent",task_type="github-release"} 2
`

func accumulateGroupMatch() map[string]string {
	return map[string]string{
		"job":       "agent_job_github_releaser_agent",
		"agent":     "github-releaser-agent",
		"task_type": "github-release",
	}
}

func accumulateLabels(bucket, outcome string) map[string]string {
	return map[string]string{
		"service":    githubapimetrics.ServiceName,
		"credential": "test-accum",
		"bucket":     bucket,
		"outcome":    outcome,
		"cluster":    "test-cluster",
	}
}

var _ = Describe("Previous counter accumulation", func() {
	It("reads only the previous values pushed under the matching group", func() {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			Expect(r.URL.Path).To(Equal("/metrics"))
			_, _ = w.Write([]byte(pushgatewayMetrics))
		}))
		DeferCleanup(srv.Close)

		previous, err := githubapimetrics.ReadPreviousCounters(
			context.Background(), srv.Client(), srv.URL, accumulateGroupMatch(),
		)
		Expect(err).NotTo(HaveOccurred())
		Expect(previous.Calls).To(ConsistOf(
			githubapimetrics.CounterValue{Bucket: "core", Outcome: "success", Value: 17},
			githubapimetrics.CounterValue{Bucket: "core", Outcome: "error", Value: 1},
		))
		Expect(previous.RateLimited).To(ConsistOf(
			githubapimetrics.CounterValue{Bucket: "core", Class: "unclassified", Value: 2},
		))
	})

	It("adds the previous values to this run's counters so the next push is cumulative", func() {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(pushgatewayMetrics))
		}))
		DeferCleanup(srv.Close)

		registry := prometheus.NewRegistry()
		metrics := githubapimetrics.New(registry, "test-accum", "test-cluster")
		metrics.IncCall("core", "success")
		metrics.IncCall("core", "success")
		metrics.IncCall("core", "error")
		metrics.IncRateLimited("core", "unclassified")

		Expect(githubapimetrics.AccumulatePreviousCounters(
			context.Background(), srv.Client(), srv.URL, accumulateGroupMatch(), metrics,
		)).To(Succeed())

		Expect(
			sampleValue(registry, "github_api_calls_total", accumulateLabels("core", "success")),
		).To(Equal(19.0))
		Expect(
			sampleValue(registry, "github_api_calls_total", accumulateLabels("core", "error")),
		).To(Equal(2.0))
		Expect(sampleValue(registry, "github_api_rate_limited_total", map[string]string{
			"service":    githubapimetrics.ServiceName,
			"credential": "test-accum",
			"bucket":     "core",
			"class":      "unclassified",
			"cluster":    "test-cluster",
		})).To(Equal(3.0))
	})

	It(
		"returns an error when the pushgateway answers non-200 and leaves the counts unchanged",
		func() {
			srv := httptest.NewServer(
				http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					w.WriteHeader(http.StatusInternalServerError)
				}),
			)
			DeferCleanup(srv.Close)

			registry := prometheus.NewRegistry()
			metrics := githubapimetrics.New(registry, "test-accum", "test-cluster")
			metrics.IncCall("core", "success")

			err := githubapimetrics.AccumulatePreviousCounters(
				context.Background(), srv.Client(), srv.URL, accumulateGroupMatch(), metrics,
			)
			Expect(err).To(HaveOccurred())
			Expect(
				sampleValue(
					registry,
					"github_api_calls_total",
					accumulateLabels("core", "success"),
				),
			).To(Equal(1.0))
		},
	)
})
