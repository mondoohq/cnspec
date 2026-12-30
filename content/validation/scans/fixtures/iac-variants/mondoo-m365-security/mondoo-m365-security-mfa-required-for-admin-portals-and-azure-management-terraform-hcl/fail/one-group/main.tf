resource "azuread_conditional_access_policy" "example" {
  display_name = "Require MFA for admin access"
  state        = "enabled"

  conditions {
    client_app_types = ["all"]

    applications {
      included_applications = ["MicrosoftAdminPortals", "797f4846-ba00-4fd7-ba43-dac1f8f63013"]
    }

    users {
      included_groups = ["22222222-3333-4444-5555-666666666666"]
    }
  }

  grant_controls {
    operator          = "OR"
    built_in_controls = ["mfa"]
  }
}
