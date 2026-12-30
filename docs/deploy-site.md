# Deploy a reviewed website

Start with a built website folder containing `index.html`. For a complete
practice run, use the **Weekend vote** sample already in PocketDeploy.

1. Choose **Open project** and select the built folder, HTML file or ZIP.
   Check a phone layout and test a real interaction. If you make changes in
   the source, rebuild it and reopen the new output. Choose **Update build**
   to keep the notes and routing. Recheck marked spots and resolve fixes
   before exporting. **Start fresh** discards the previous feedback.
2. Save feedback you want to keep. Choose **Export site → View files**.
   Review the list and fix missing assets. Check that external services will
   work from the final domain. A request to `localhost` will run against the
   visitor's own device.
3. Choose **Download site ZIP**. Extract it into an empty folder. The folder
   you upload should contain `index.html` directly, alongside scripts, styles
   and images. The ZIP contains the original website files, with no reviewer
   controls, messages, QR links or browser storage.
4. Use any static host. For example, sign in to [Netlify Drop](https://app.netlify.com/drop)
   and drop the extracted folder. This uploads the website to Netlify and
   creates a public site. You can also use your existing host's upload tool.
5. Open the resulting HTTPS URL on a phone using cellular data. Refresh a
   nested page and test a form or button. Stop PocketDeploy and confirm the
   hosted site still works. The laptop and local review link are no longer
   involved.

## Single-page apps

The dashboard's routing switch changes preview behavior only. If your
JavaScript app handles paths like `/checkout`, set a fallback to
`/index.html` on your host. On Netlify, add a file named `_redirects` at the
root of the **extracted output** before uploading, with this line:

```text
/*  /index.html  200
```

Use your host's equivalent rewrite for other services. Apps served under a
subdirectory may also need a matching asset base path in their build settings.

## Automate the file checks

```sh
./pocketdeploy check --strict ./my-site
./pocketdeploy pack --strict -o site.zip ./my-site
```

Strict mode returns a nonzero exit status on any warning, including external
resources. Omit `--strict` if those dependencies are intentional. The checks
look for common literal references in up to 4 MiB of HTML, JavaScript and CSS.
They cannot verify every dynamic request or run a backend. Reopen the ZIP
in PocketDeploy to test the actual package before uploading.
