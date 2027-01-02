resource "azapi_resource" "ipv6" {
  type      = "Microsoft.Sql/servers/ipv6FirewallRules@2021-11-01"
  name      = "example"
  parent_id = azurerm_mssql_server.example.id
  body = {
    properties = {
      startIPv6Address = "2001:db8:0:1::"
      endIPv6Address   = "2001:db8:0:1:ffff:ffff:ffff:ffff"
    }
  }
}
