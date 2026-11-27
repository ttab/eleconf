# Read only for the environment with the id "tt-stage" (PLACEHOLDER id).
# Addresses are PLACEHOLDER values.

environment {
  name     = "TT"
  language = "sv-se"
  label    = "stage"
}

# The owning environment's core module goes in its own file.
core {
  version = "v1.4.0" # PLACEHOLDER
}

services = {
  repository = "https://repository.api.stage.tt.se" # PLACEHOLDER
}

host {
  observability_collector = "https://faro.stage.tt.se/collect" # PLACEHOLDER

  ui_configuration = {
    theme = "tt"
  }
}
