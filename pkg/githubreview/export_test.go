// Copyright (c) 2026 Benjamin Borbe All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package githubreview

// NewHTTPClientForTest exposes newHTTPClientWithBase for external tests.
// Mirrors githubchangelog/export_test.go.
var NewHTTPClientForTest = newHTTPClientWithBase

// APIBaseFromEnv exposes apiBaseFromEnv for external tests, so the
// production default and the environment override can both be asserted.
var APIBaseFromEnv = apiBaseFromEnv
