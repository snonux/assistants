#!/usr/bin/env bash
set -euo pipefail
out=$1
sdk=${ANDROID_HOME:-${ANDROID_SDK_ROOT:?Set ANDROID_HOME to the Android SDK}}
tools="$sdk/build-tools/${ANDROID_BUILD_TOOLS:-36.0.0}"
platform="$sdk/platforms/android-${ANDROID_PLATFORM:-36}/android.jar"
mkdir -p "$out/java" "$out/classes" "$out/dex"
cat > "$out/AndroidManifest.xml" <<'XML'
<manifest xmlns:android="http://schemas.android.com/apk/res/android" package="test.approval.distributor">
    <uses-sdk android:minSdkVersion="24" android:targetSdkVersion="33"/>
    <application android:label="Approval test distributor">
        <activity android:name=".Start" android:exported="true"/>
        <receiver android:name=".Distributor" android:exported="true">
            <intent-filter><action android:name="org.unifiedpush.android.distributor.REGISTER"/></intent-filter>
        </receiver>
    </application>
</manifest>
XML
cat > "$out/java/Start.java" <<'JAVA'
package test.approval.distributor;
public final class Start extends android.app.Activity {
    @Override public void onCreate(android.os.Bundle state) {
        super.onCreate(state);
        finish();
    }
}
JAVA
cat > "$out/java/Distributor.java" <<'JAVA'
package test.approval.distributor;
import android.content.BroadcastReceiver;
import android.content.Context;
import android.content.Intent;
import android.content.SharedPreferences;
import android.util.Base64;

public final class Distributor extends BroadcastReceiver {
    @Override public void onReceive(Context context, Intent in) {
        SharedPreferences store = context.getSharedPreferences("connector", Context.MODE_PRIVATE);
        String action = in.getAction();
        Intent out = new Intent().setPackage("org.buetow.assistants");
        if ("org.unifiedpush.android.distributor.REGISTER".equals(action)) {
            String token = in.getStringExtra("token");
            store.edit().putString("token", token).apply();
            out.setAction("org.unifiedpush.android.connector.NEW_ENDPOINT");
            out.putExtra("endpoint", "https://relay.example.test/upABCDEFGHIJKL?up=1");
            out.putExtra("token", token);
        } else if ("test.approval.distributor.PUSH".equals(action)) {
            String token = store.getString("token", null);
            if (token == null) throw new IllegalStateException("Assistants has not registered");
            out.setAction("org.unifiedpush.android.connector.MESSAGE");
            out.putExtra("token", token);
            out.putExtra("bytesMessage", Base64.decode(in.getStringExtra("record"), Base64.DEFAULT));
        } else {
            return;
        }
        context.sendBroadcast(out, null, android.app.BroadcastOptions.makeBasic()
            .setShareIdentityEnabled(true).toBundle());
    }
}
JAVA
javac --release 8 -classpath "$platform" -d "$out/classes" "$out"/java/*.java
"$tools/d8" --min-api 24 --lib "$platform" --output "$out/dex" "$out"/classes/test/approval/distributor/*.class
"$tools/aapt2" link -I "$platform" --manifest "$out/AndroidManifest.xml" -o "$out/unsigned.apk"
python3 - "$out" <<'PY'
import os, sys, zipfile
base=sys.argv[1]
with zipfile.ZipFile(os.path.join(base,"unsigned.apk"),"a") as z:
    z.write(os.path.join(base,"dex","classes.dex"),"classes.dex")
PY
"$tools/zipalign" -f 4 "$out/unsigned.apk" "$out/aligned.apk"
"$tools/apksigner" sign --ks "${APPROVAL_TEST_KEYSTORE:-$HOME/.android/debug.keystore}" --ks-pass pass:android --out "$out/distributor.apk" "$out/aligned.apk"
