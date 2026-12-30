resource "azurerm_kubernetes_cluster" "example" {
  name                = "example-aks"
  resource_group_name = "example"
  location            = "westeurope"
  dns_prefix          = "example"

  default_node_pool {
    name       = "system"
    node_count = 2
    vm_size    = "Standard_D2s_v5"
    enable_node_public_ip = true
  }

  identity {
    type = "SystemAssigned"
  }

  node_provisioning_profile {
    mode = "Manual"
  }
}
