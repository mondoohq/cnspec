resource "aws_sagemaker_endpoint_configuration" "example" {
  name = "example"

  production_variants {
    variant_name = "primary"
    model_name   = "example-model"

    serverless_config {
      max_concurrency   = 20
      memory_size_in_mb = 2048
    }
  }
}
