The DarkPay Android app (source: android/darkpay) is built by CI and placed
here as darkpay-unsigned.apk before the hub is built; the hub signs it with
its own key when the app is first downloaded (apksign.go). version.txt is the
app version the build carries. Local builds without the app serve no APK.
