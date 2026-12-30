resource "vault_mount" "pki" {
  path                  = "pki-crl-pass"
  type                  = "pki"
  max_lease_ttl_seconds = 315360000
}

resource "vault_pki_secret_backend_crl_config" "crl" {
  backend = vault_mount.pki.path
  expiry  = "72h"
  disable = false
}
