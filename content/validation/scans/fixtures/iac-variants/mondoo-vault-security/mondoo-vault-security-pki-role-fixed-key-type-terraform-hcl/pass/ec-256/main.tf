resource "vault_mount" "pki" {
  path                  = "pki-key-pass"
  type                  = "pki"
  max_lease_ttl_seconds = 315360000
}

resource "vault_pki_secret_backend_role" "web" {
  backend         = vault_mount.pki.path
  name            = "web"
  allowed_domains = ["example.com"]
  key_type        = "ec"
  key_bits        = 256
}
