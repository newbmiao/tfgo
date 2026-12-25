package main

import rego.v1

deny contains "Example policy rejected a blocked label" if {
    some file in input
    file.contents.locals.example_label == "blocked"
}
