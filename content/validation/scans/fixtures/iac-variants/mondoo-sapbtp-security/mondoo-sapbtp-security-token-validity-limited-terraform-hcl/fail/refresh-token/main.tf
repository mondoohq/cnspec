# Copyright Mondoo, Inc. 2024, 2026
# SPDX-License-Identifier: BUSL-1.1

terraform {
  required_providers {
    btp = {
      source = "SAP/btp"
    }
  }
}

resource "btp_globalaccount_security_settings" "example" {
  refresh_token_validity = 2592000
}
