resource "azuread_conditional_access_policy" "example" {
  display_name = "Require MFA for admin access"
  state        = "enabledForReportingButNotEnforced"

  conditions {
    client_app_types = ["all"]

    applications {
      included_applications = ["MicrosoftAdminPortals", "797f4846-ba00-4fd7-ba43-dac1f8f63013"]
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
