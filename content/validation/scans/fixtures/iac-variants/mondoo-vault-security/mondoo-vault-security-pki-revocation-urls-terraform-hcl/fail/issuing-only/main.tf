resource "vault_mount" "pki" {
  path                  = "pki-urls-fail"
  type                  = "pki"
  max_lease_ttl_seconds = 315360000
}

resource "vault_pki_secret_backend_config_urls" "urls" {
  backend              = vault_mount.pki.path
  issuing_certificates = ["https://vault.example.com:8200/v1/pki/ca"]
}
