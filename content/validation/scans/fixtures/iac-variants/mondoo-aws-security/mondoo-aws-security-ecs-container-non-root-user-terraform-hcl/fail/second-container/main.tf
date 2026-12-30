resource "aws_ecs_task_definition" "example" {
  family = "example"
  container_definitions = jsonencode([
    {
      name      = "app"
      image     = "nginx"
      essential = true
      user      = "1000:1000"
    },
    {
      name      = "sidecar"
      image     = "busybox"
      essential = true
      user      = "0:0"
    }
  ])
}
