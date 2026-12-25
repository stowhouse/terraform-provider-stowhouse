terraform {
  required_providers {
    stowhouse = {
      source = "stowhouse/stowhouse"
    }
  }
}

# endpoint and token may also come from STOWHOUSE_ENDPOINT and STOWHOUSE_TOKEN.
provider "stowhouse" {
  endpoint = "https://stowhouse.example.com"
}
