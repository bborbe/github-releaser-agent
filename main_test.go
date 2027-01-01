// Copyright (c) 2026 Benjamin Borbe All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package main_test

import (
	"os/exec"
	"testing"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/onsi/gomega/format"
	"github.com/onsi/gomega/gexec"
)

var binaryPath string

var _ = BeforeSuite(func() {
	var err error
	binaryPath, err = gexec.Build("github.com/bborbe/github-releaser-agent", "-mod=mod")
	Expect(err).NotTo(HaveOccurred())
})

var _ = AfterSuite(func() {
	gexec.CleanupBuildArtifacts()
})

var _ = Describe("Main", func() {
	It("Compiles", func() {
		Expect(binaryPath).NotTo(BeEmpty())
	})

	It("accepts --cluster and still fails on the missing required task input", func() {
		command := exec.Command(binaryPath, "--cluster", "nuke-dev")
		// An empty environment, not the inherited one: an agent pod running this
		// suite as a gate carries its own TASK_CONTENT, TASK_ID and BRANCH, and
		// with those set the binary no longer misses its task input but starts
		// working on that pod's task.
		command.Env = []string{}
		session, err := gexec.Start(command, GinkgoWriter, GinkgoWriter)
		Expect(err).NotTo(HaveOccurred())
		Eventually(session).Should(gexec.Exit())

		output := string(session.Out.Contents()) + string(session.Err.Contents())
		Expect(output).To(ContainSubstring("task-content"))
		Expect(output).NotTo(ContainSubstring("flag provided but not defined"))
		Expect(output).NotTo(ContainSubstring("unknown flag"))
	})
})

func TestSuite(t *testing.T) {
	time.Local = time.UTC
	format.TruncatedDiff = false
	RegisterFailHandler(Fail)
	suiteConfig, reporterConfig := GinkgoConfiguration()
	suiteConfig.Timeout = 60 * time.Second
	RunSpecs(t, "Main Suite", suiteConfig, reporterConfig)
}
