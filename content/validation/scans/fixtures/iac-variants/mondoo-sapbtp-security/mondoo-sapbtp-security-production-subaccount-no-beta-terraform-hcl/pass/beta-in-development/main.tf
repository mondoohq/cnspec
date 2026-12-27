# Copyright Mondoo, Inc. 2024, 2026
# SPDX-License-Identifier: BUSL-1.1

terraform {
  required_providers {
    btp = {
      source = "SAP/btp"
    }
  }
}

resource "btp_subaccount" "example" {
  name         = "Example"
  subdomain    = "example"
  region       = "eu10"
  usage        = "NOT_USED_FOR_PRODUCTION"
  beta_enabled = true
}
