# Read only for the environment with the id "tt-prod" (PLACEHOLDER id).
# Addresses are PLACEHOLDER values.

environment {
  name     = "TT"
  language = "sv-se"
  label    = "production"
}

core {
  version = "v1.4.0" # PLACEHOLDER
}

services = {
  repository = "https://repository.api.tt.se" # PLACEHOLDER
}

host {
  observability_collector = "https://faro.tt.se/collect" # PLACEHOLDER

  ui_configuration = {
    theme = "tt"
  }
}
