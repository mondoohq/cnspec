resource "azuread_conditional_access_policy" "example" {
  display_name = "Require MFA for one application"
  state        = "enabled"

  conditions {
    client_app_types = ["all"]

    applications {
      included_applications = ["00000002-0000-0ff1-ce00-000000000000"]
    }

    users {
      included_users = ["All"]
    }
  }

  grant_controls {
    operator          = "OR"
    built_in_controls = ["mfa"]
  }
}
