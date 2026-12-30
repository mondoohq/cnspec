resource "aws_ecs_task_definition" "example" {
  family = "example"
  container_definitions = jsonencode([
    {
      name       = "app"
      image      = "nginx"
      essential  = true
      privileged = false
    },
    {
      name       = "sidecar"
      image      = "busybox"
      essential  = true
      privileged = true
    }
  ])
}
