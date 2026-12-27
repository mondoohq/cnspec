# Copyright Mondoo, Inc. 2024, 2026
# SPDX-License-Identifier: BUSL-1.1

terraform {
  required_providers {
    btp = {
      source = "SAP/btp"
    }
  }
}

resource "btp_subaccount_security_settings" "example" {
  subaccount_id       = "6aa64c2f-38c1-49a9-b2e8-cf9fea769b7f"
  iframe_domains_list = ["https://portal.example.com", "https://*.example.com"]
}
