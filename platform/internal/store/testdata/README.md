# Databases made by published versions

`preview-2.db` was made by IBRAMENU 3.0.0-preview.2 itself (the code at tag
`v3.0.0-preview.2`, run as `ibramenu demo`), so everything in it is made up. Through
its API it got a patch window for the server dns, a check of media and dns, and a
workflow for media that ran once and was then removed. The server dns, the newest one,
was then removed with the statement preview 2 uses. Sign-ins and most usage samples
were deleted to keep the file small.

So it holds what an update must cope with: schedules that still name server 3,
history of server 3 and of schedule 6, and the highest numbers free to be given out again.
`TestADatabaseOfPreview2IsUpdated` opens a copy of it with the current code.
