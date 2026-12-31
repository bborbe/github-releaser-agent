// Copyright (c) 2026 Benjamin Borbe All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package githubapimetrics

import (
	"context"
	"net/http"
	"strings"

	"github.com/bborbe/errors"
	"github.com/prometheus/common/expfmt"
	"github.com/prometheus/common/model"
)

// CounterValue is one github_api_* counter value read back from the
// pushgateway. Outcome is set for github_api_calls_total, Class for
// github_api_rate_limited_total.
type CounterValue struct {
	Bucket  string
	Outcome string
	Class   string
	Value   float64
}

// PreviousCounters holds the values the previous run already pushed under the
// same pushgateway group.
type PreviousCounters struct {
	Calls       []CounterValue
	RateLimited []CounterValue
}

// ReadPreviousCounters reads the pushgateway's /metrics and returns the
// github_api_* counter values stored under the group whose labels match every
// entry in match (for example job, agent and task_type).
//
// The pushgateway REPLACES a group's series on every push, so a run-once
// process that pushes only its own run total leaves the series flat across
// runs and increase() reads near zero. Adding these previous values to the
// current run's counters before the push makes the pushed value cumulative
// across runs.
func ReadPreviousCounters(
	ctx context.Context,
	client *http.Client,
	pushgatewayURL string,
	match map[string]string,
) (*PreviousCounters, error) {
	if client == nil {
		client = http.DefaultClient
	}
	url := strings.TrimRight(pushgatewayURL, "/") + "/metrics"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, errors.Wrapf(ctx, err, "create pushgateway metrics request %s", url)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, errors.Wrapf(ctx, err, "get pushgateway metrics %s", url)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, errors.Errorf(
			ctx,
			"pushgateway metrics %s returned status %d",
			url,
			resp.StatusCode,
		)
	}
	parser := expfmt.NewTextParser(model.UTF8Validation)
	families, err := parser.TextToMetricFamilies(resp.Body)
	if err != nil {
		return nil, errors.Wrapf(ctx, err, "parse pushgateway metrics %s", url)
	}
	previous := &PreviousCounters{}
	for name, family := range families {
		if name != "github_api_calls_total" && name != "github_api_rate_limited_total" {
			continue
		}
		for _, metric := range family.GetMetric() {
			labels := map[string]string{}
			for _, label := range metric.GetLabel() {
				labels[label.GetName()] = label.GetValue()
			}
			if !matches(labels, match) {
				continue
			}
			value := metric.GetCounter().GetValue()
			switch name {
			case "github_api_calls_total":
				previous.Calls = append(previous.Calls, CounterValue{
					Bucket:  labels["bucket"],
					Outcome: labels["outcome"],
					Value:   value,
				})
			case "github_api_rate_limited_total":
				previous.RateLimited = append(previous.RateLimited, CounterValue{
					Bucket: labels["bucket"],
					Class:  labels["class"],
					Value:  value,
				})
			}
		}
	}
	return previous, nil
}

func matches(labels, match map[string]string) bool {
	for key, want := range match {
		if labels[key] != want {
			return false
		}
	}
	return true
}

// AddTo adds the previously pushed values onto rec, so the next push carries
// the cumulative total.
func (p *PreviousCounters) AddTo(rec Metrics) {
	if p == nil || rec == nil {
		return
	}
	for _, v := range p.Calls {
		rec.AddCalls(v.Bucket, v.Outcome, v.Value)
	}
	for _, v := range p.RateLimited {
		rec.AddRateLimited(v.Bucket, v.Class, v.Value)
	}
}

// AccumulatePreviousCounters reads the values the previous run pushed under
// the group matching match and adds them to rec. A read failure is returned so
// the caller can log it and still push this run's own values.
func AccumulatePreviousCounters(
	ctx context.Context,
	client *http.Client,
	pushgatewayURL string,
	match map[string]string,
	rec Metrics,
) error {
	previous, err := ReadPreviousCounters(ctx, client, pushgatewayURL, match)
	if err != nil {
		return err
	}
	previous.AddTo(rec)
	return nil
}
