resource "aws_instance" "example" {
  ami           = "ami-0123456789abcdef0"
  instance_type = "m6i.large"
  subnet_id     = "subnet-0123456789abcdef0"

  metadata_options {
    http_tokens = "required"
  }
}

resource "aws_network_interface_attachment" "second" {
  instance_id          = aws_instance.example.id
  network_interface_id = "eni-0123456789abcdef0"
  device_index         = 1
}
