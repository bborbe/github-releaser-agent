// Copyright (c) 2026 Benjamin Borbe All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package maintainerconfig

// NewHTTPFetcherForTest constructs a fetcher pointed at a custom API base
// URL. Exported only via export_test.go so tests can substitute httptest
// server URLs without exposing the seam in the production API.
var NewHTTPFetcherForTest = newHTTPFetcherWithBase

// APIBaseFromEnv exposes apiBaseFromEnv for external tests, so the
// production default and the environment override can both be asserted.
var APIBaseFromEnv = apiBaseFromEnv
