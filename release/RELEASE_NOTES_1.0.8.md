# v1.0.8

Safer shutdown and two more masked secret forms.

- Closing Marshal now stops a check that is still running in the background and removes its temporary checkout first, instead of leaving it to write in your repository.
- Marshal now recognises two more secret forms and masks them: `curl -u user:password` and quoted database password assignments.
