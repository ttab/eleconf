# The environment's content: what every installation following this
# branch has in common. A deployment of elephant-environment is one
# environment, and these blocks are its content; stage follows develop and
# production main. Service addresses, the observability collector and the
# label differ between installations and are each deployment's
# configuration, never kept here.
#
# The plugin ids, versions, settings, flags and unit subjects below are
# PLACEHOLDER values standing in for TT's real ones.

environment {
  name     = "TT"
  language = "sv-se"
}

core {
  version = "v1.0.0" # PLACEHOLDER
}

# A plugin from the hub, with its settings as an HCL object.
plugin "se.tt.print" { # PLACEHOLDER
  version = "v1.0.0" # PLACEHOLDER

  settings = {
    default_layout = "broadsheet" # PLACEHOLDER
  }
}

# A built-in plugin: no version, settings only.
plugin "core.editor" { # PLACEHOLDER
  settings = {
    spellcheck = true # PLACEHOLDER
  }
}

flags = {
  "new-planning" = true # PLACEHOLDER
}

unit "core://unit/sport" { # PLACEHOLDER
  plugin "se.tt.results" { # PLACEHOLDER
    version = "v1.0.0" # PLACEHOLDER
  }

  flags = {
    "live-scores" = true # PLACEHOLDER
  }

  preferred_handlers = {
    "core/article" = "se.tt.print" # PLACEHOLDER
  }
}

host {
  ui_configuration = {
    theme = "tt" # PLACEHOLDER
  }
}
