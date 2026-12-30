resource "vault_mount" "pki" {
  path                  = "pki-tidy-fail"
  type                  = "pki"
  max_lease_ttl_seconds = 315360000
}

resource "vault_pki_secret_backend_config_auto_tidy" "tidy" {
  backend            = vault_mount.pki.path
  enabled            = true
  tidy_revoked_certs = true
}
