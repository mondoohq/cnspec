resource "cloudflare_ruleset" "waf" {
  zone_id = "0da42c8d2132a9ddaf714f9e7c920711"
  name    = "Managed rules"
  kind    = "zone"
  phase   = "http_ratelimit"
  rules = [
    {
      ref        = "execute_cloudflare_managed_ruleset"
      expression = "true"
      action     = "block"
      action_parameters = {
        id = "efb7b8c949ac4650a09736fc376e9aee"
      }
    }
  ]
}
