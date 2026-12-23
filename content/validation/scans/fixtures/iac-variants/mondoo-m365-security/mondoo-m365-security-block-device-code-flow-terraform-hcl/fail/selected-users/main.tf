resource "azuread_conditional_access_policy" "block_device_code_flow" {
  display_name = "Block device code flow"
  state        = "enabled"

  conditions {
    client_app_types                     = ["all"]
    authentication_flow_transfer_methods = ["deviceCodeFlow"]

    applications {
      included_applications = ["All"]
    }

    users {
      included_users = ["11111111-1111-1111-1111-111111111111"]
      excluded_users = ["00000000-0000-0000-0000-000000000000"]
    }
  }

  grant_controls {
    operator          = "OR"
    built_in_controls = ["block"]
  }
}
