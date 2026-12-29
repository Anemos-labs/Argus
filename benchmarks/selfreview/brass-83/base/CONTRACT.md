# Worker scheduling

Round-robin turns apply to installations. Within the selected installation
the oldest runnable pull request gets the slot. A pull request can have one
queued successor while an older review is still finishing. Leave that
successor in place until its worker leaves the running set.

Skip an installation only when it has no runnable job. A worker waits on
the condition variable when nothing is runnable across the whole queue.
A new installation gets a turn before repeating the most recent one.
