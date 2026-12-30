resource "azapi_resource" "ipv6" {
  type      = "Microsoft.Sql/servers/ipv6FirewallRules@2021-11-01"
  name      = "example"
  parent_id = azurerm_mssql_server.example.id
  body = {
    properties = {
      startIPv6Address = "2000::"
      endIPv6Address   = "3fff:ffff:ffff:ffff:ffff:ffff:ffff:ffff"
    }
  }
}
