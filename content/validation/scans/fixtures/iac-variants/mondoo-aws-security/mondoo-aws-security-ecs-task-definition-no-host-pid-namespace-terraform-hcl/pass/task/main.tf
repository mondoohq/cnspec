# Compliant: containers of the task share a namespace, not the host.
resource "aws_ecs_task_definition" "example" {
  family = "example"
  pid_mode = "task"

  container_definitions = jsonencode([
    {
      name      = "app"
      image     = "public.ecr.aws/docker/library/nginx:stable"
      memory    = 256
      essential = true
    }
  ])
}
