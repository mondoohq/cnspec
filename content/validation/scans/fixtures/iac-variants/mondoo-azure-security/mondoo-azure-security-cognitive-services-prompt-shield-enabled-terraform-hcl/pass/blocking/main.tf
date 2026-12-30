resource "azurerm_cognitive_account_rai_policy" "example" {
  name                 = "block-prompt-attacks"
  cognitive_account_id = azurerm_cognitive_account.example.id
  base_policy_name     = "Microsoft.Default"

  content_filter {
    name               = "Hate"
    source             = "Prompt"
    filter_enabled     = true
    block_enabled      = true
    severity_threshold = "Medium"
  }
  content_filter {
    name           = "Jailbreak"
    source         = "Prompt"
    filter_enabled = true
    block_enabled  = true
  }
}
