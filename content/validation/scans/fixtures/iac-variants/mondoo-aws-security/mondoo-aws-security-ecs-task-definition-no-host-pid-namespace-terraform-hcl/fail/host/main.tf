# Non-compliant: containers join the process namespace of the host.
resource "aws_ecs_task_definition" "example" {
  family = "example"
  pid_mode = "host"

  container_definitions = jsonencode([
    {
      name      = "app"
      image     = "public.ecr.aws/docker/library/nginx:stable"
      memory    = 256
      essential = true
    }
  ])
}
