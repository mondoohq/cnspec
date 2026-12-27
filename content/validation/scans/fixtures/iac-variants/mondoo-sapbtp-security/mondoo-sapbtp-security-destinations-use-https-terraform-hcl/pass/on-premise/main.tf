# Copyright Mondoo, Inc. 2024, 2026
# SPDX-License-Identifier: BUSL-1.1

terraform {
  required_providers {
    btp = {
      source = "SAP/btp"
    }
  }
}

resource "btp_subaccount_destination" "example" {
  subaccount_id = "6aa64c2f-38c1-49a9-b2e8-cf9fea769b7f"
  name          = "example-api"
  type          = "HTTP"
  proxy_type    = "OnPremise"
  url           = "http://erp.internal:8000"
}
