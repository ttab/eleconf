document "core/place" {
  statuses = ["cancelled", "usable"]

  workflow = {
    step_zero  = "draft"
    checkpoint = "usable"
    negative_checkpoint = "unpublished"
    steps = [
      "draft",
      "cancelled",
    ]
  }
}

document "core/person" {
  statuses = ["cancelled", "usable"]

  workflow = {
    step_zero  = "draft"
    checkpoint = "usable"
    negative_checkpoint = "unpublished"
    steps = [
      "draft",
      "cancelled",
    ]
  }
}

document "core/story" {
  statuses = ["cancelled", "usable"]

  bounded_collection = true

  workflow = {
    step_zero  = "draft"
    checkpoint = "usable"
    negative_checkpoint = "unpublished"
    steps = [
      "draft",
      "cancelled",
    ]
  }
}

document "core/channel" {
  statuses = ["cancelled", "usable"]

  bounded_collection = true
}

document "core/section" {
  statuses = ["cancelled", "usable"]

  bounded_collection = true
}

document "core/organisation" {
  statuses = ["cancelled", "usable"]

  workflow = {
    step_zero  = "draft"
    checkpoint = "usable"
    negative_checkpoint = "unpublished"
    steps = [
      "draft",
      "cancelled",
    ]
  }
}

document "core/category" {
  statuses = ["cancelled", "usable"]

  bounded_collection = true
}

document "core/content-source" {
  statuses = ["usable"]

  bounded_collection = true
}
