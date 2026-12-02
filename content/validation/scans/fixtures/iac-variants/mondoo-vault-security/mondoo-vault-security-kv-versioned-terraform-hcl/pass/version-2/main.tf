resource "vault_mount" "kv" {
  path = "kv-pass"
  type = "kv"

  options = {
    version = "2"
  }
}
