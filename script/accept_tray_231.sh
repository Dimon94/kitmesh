#!/bin/bash
set -eu
export HOME="$XDG_RUNTIME_DIR/desktop" GDK_BACKEND=x11
export XDG_CONFIG_HOME="$HOME/.config"
mkdir -p "$XDG_CONFIG_HOME"
if [[ "$SCENARIO" == panel ]]; then
  dbus-update-activation-environment HOME XDG_CONFIG_HOME
  dpkg-query -W xfce4-panel libdbusmenu-gtk3-4
  dir="$XDG_CONFIG_HOME/xfce4/xfconf/xfce-perchannel-xml"
  mkdir -p "$dir"
  cat > "$dir/xfce4-panel.xml" <<'XML'
<?xml version="1.0" encoding="UTF-8"?>
<channel name="xfce4-panel" version="1.0">
  <property name="configver" type="int" value="2"/>
  <property name="panels" type="array">
    <value type="int" value="1"/>
    <property name="panel-1" type="empty">
      <property name="position" type="string" value="p=6;x=640;y=0"/>
      <property name="position-locked" type="bool" value="true"/>
      <property name="length" type="uint" value="4"/>
      <property name="size" type="uint" value="44"/>
      <property name="plugin-ids" type="array"><value type="int" value="1"/></property>
    </property>
  </property>
  <property name="plugins" type="empty">
    <property name="plugin-1" type="string" value="systray">
      <property name="icon-size" type="int" value="30"/>
      <property name="menu-is-primary" type="bool" value="true"/>
    </property>
  </property>
</channel>
XML
elif [[ "$SCENARIO" == reject ]]; then
  cat > "$HOME/reject.conf" <<'XML'
<busconfig>
  <type>session</type>
  <listen>unix:tmpdir=/tmp</listen>
  <policy context="default">
    <allow send_destination="*"/>
    <allow receive_sender="*"/>
    <deny own="*"/>
  </policy>
</busconfig>
XML
  export REJECT_BUS=$(dbus-daemon --config-file="$HOME/reject.conf" --fork --print-address=1)
fi
openbox &
python3 -u -B script/accept_tray_231.py "$1" "$2"
