resource "cloudflare_ruleset" "waf" {
  zone_id = "0da42c8d2132a9ddaf714f9e7c920711"
  name    = "Managed rules"
  kind    = "zone"
  phase   = "http_request_firewall_managed"
  rules {
    expression = "true"
    action     = "execute"
    action_parameters {
      id = "efb7b8c949ac4650a09736fc376e9aee"
      overrides {
        sensitivity_level = "eoff"
      }
    }
  }
}
