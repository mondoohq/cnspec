resource "aws_autoscaling_group" "example" {
  name                = "example"
  min_size            = 1
  max_size            = 4
  vpc_zone_identifier = ["subnet-0123456789abcdef0", "subnet-0fedcba9876543210"]

  mixed_instances_policy {
    launch_template {
      launch_template_specification {
        launch_template_id = "lt-0123456789abcdef0"
        version            = "$Latest"
      }

      override {
        instance_type = "m6i.large"
      }

      override {
        instance_type = "m5.large"
      }

      override {
        instance_type = "m6a.large"
      }
    }
  }
}
