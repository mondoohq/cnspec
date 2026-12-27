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
  treat_users_with_same_email_as_same_user = true
}
