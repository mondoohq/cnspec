resource "aws_sagemaker_endpoint_configuration" "example" {
  name = "example"

  production_variants {
    variant_name = "primary"
    model_name   = "example-model"
    instance_type = "ml.m5.large"

    initial_instance_count = 1
  }

  async_inference_config {
    output_config {
      s3_output_path = "s3://example-bucket/output/"
    }
  }
}
