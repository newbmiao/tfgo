terraform {
  required_version = ">= 1.4"
  backend "local" {}
}

resource "terraform_data" "sample" {
  input = "demo"
}

output "sample" {
  value = terraform_data.sample.output
}
