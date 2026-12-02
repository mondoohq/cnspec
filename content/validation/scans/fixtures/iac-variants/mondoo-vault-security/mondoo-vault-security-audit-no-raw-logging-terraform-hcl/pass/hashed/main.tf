resource "vault_audit" "file" {
  type = "file"
  path = "file-hashed"

  options = {
    file_path = "/tmp/audit-hashed.log"
  }
}
