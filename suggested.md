```go
vault, err := mega.OpenVault("https://mega.nz/folder/9TU0kRAQ#iqxmTLDgPfyGztfD4Iu4NQ")
if err != nil {
    panic(err)
}
defer vault.Close()

filepaths := make([]string, 0)

// Lazy read? Don't dump thousands into memory
for entry := range vault.Scan() {
    if !entry.Directory {
        filepaths = append(filepaths, entry.Name)
    }

    for innerEntry := range vault.Open(&entry) {
        // This is potentially recursive, it could have even more folders inside or other files.
    }
}

for fp := range filepaths {
    err := vault.Download(fp, "distPath")
}

allEntries := vault.ScanAll() // not lazy, dumps everything instantly

```