# Compliant: no pid_mode, each container has its own process namespace.
resource "aws_ecs_task_definition" "example" {
  family = "example"

  container_definitions = jsonencode([
    {
      name      = "app"
      image     = "public.ecr.aws/docker/library/nginx:stable"
      memory    = 256
      essential = true
    }
  ])
}
