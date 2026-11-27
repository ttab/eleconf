# Read only for the environment with the id "tt-stage" (PLACEHOLDER: the
# id stage's environment is created with), and skipped for every other
# environment. It holds stage's identity, the public service addresses a
# browser uses, and the host settings. Production's file follows when
# production is configured; its id must differ from stage's.

environment {
  name     = "TT"
  language = "sv-se"
  label    = "stage"
}

services = {
  repository = "https://repository.api.stage.tt.se" # PLACEHOLDER
}

host {
  observability_collector = "https://faro.stage.tt.se/collect" # PLACEHOLDER

  ui_configuration = {
    theme = "tt" # PLACEHOLDER
  }
}
