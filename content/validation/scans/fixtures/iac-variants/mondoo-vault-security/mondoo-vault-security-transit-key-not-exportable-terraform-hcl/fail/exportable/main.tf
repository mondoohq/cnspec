resource "vault_mount" "transit" {
  path = "transit-fail"
  type = "transit"
}

resource "vault_transit_secret_backend_key" "app" {
  backend                = vault_mount.transit.path
  name                   = "app"
  type                   = "aes256-gcm96"
  exportable             = true
  allow_plaintext_backup = true
}
