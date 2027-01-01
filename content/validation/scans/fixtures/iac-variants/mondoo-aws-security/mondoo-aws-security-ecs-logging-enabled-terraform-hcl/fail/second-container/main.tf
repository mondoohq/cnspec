resource "aws_ecs_task_definition" "example" {
  family = "example"
  container_definitions = jsonencode([
    {
      name             = "app"
      image            = "nginx"
      essential        = true
      logConfiguration = {
        logDriver = "awslogs"
        options   = {
          "awslogs-group"         = "/ecs/app"
          "awslogs-region"        = "us-east-1"
          "awslogs-stream-prefix" = "app"
        }
      }
    },
    {
      name      = "sidecar"
      image     = "busybox"
      essential = true
    }
  ])
}
