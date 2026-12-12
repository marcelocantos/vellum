// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

// Package confluence publishes a Markdown file to a Confluence Cloud page.
//
// Pages use REST API v2. Attachment upload uses REST API v1, because v2
// can list attachments but cannot add them. The API token is read from
// the OS keychain and is never written to a log, an error, or a flag.
package confluence
