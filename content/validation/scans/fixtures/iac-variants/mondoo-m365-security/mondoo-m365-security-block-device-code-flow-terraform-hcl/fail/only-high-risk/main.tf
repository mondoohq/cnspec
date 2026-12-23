resource "azuread_conditional_access_policy" "block_device_code_flow" {
  display_name = "Block device code flow"
  state        = "enabled"

  conditions {
    client_app_types                     = ["all"]
    authentication_flow_transfer_methods = ["deviceCodeFlow"]
    sign_in_risk_levels                  = ["high"]

    applications {
      included_applications = ["All"]
    }

    users {
      included_users = ["All"]
      excluded_users = ["00000000-0000-0000-0000-000000000000"]
    }
  }

  grant_controls {
    operator          = "OR"
    built_in_controls = ["block"]
  }
}
