resource "vault_mount" "transit" {
  path = "transit-pass"
  type = "transit"
}

resource "vault_transit_secret_backend_key" "app" {
  backend = vault_mount.transit.path
  name    = "app"
  type    = "aes256-gcm96"
}
