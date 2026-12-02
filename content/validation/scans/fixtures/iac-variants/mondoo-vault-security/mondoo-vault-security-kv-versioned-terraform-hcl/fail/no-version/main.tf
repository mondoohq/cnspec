resource "vault_mount" "kv" {
  path = "kv-fail"
  type = "kv"
}
