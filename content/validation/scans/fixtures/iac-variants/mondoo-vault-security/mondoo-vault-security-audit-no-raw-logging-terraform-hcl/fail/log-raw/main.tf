resource "vault_audit" "file" {
  type = "file"
  path = "file-raw"

  options = {
    file_path = "/tmp/audit-raw.log"
    log_raw   = "true"
  }
}
