const { Gio } = imports.gi;
const Keyboard = imports.ui.status.keyboard;

const api = `<node>
  <interface name="io.github.abakum.ctlr.InputSources">
    <method name="List"><arg type="s" direction="out"/></method>
    <method name="Get"><arg type="s" direction="out"/></method>
    <method name="Set">
      <arg type="s" direction="in"/>
      <arg type="b" direction="out"/>
      <arg type="s" direction="out"/>
    </method>
  </interface>
</node>`;

class Extension {
    enable() {
        this._object = Gio.DBusExportedObject.wrapJSObject(api, this);
        this._object.export(Gio.DBus.session, '/io/github/abakum/ctlr/InputSources');
    }

    disable() {
        if (this._object)
            this._object.unexport();
        this._object = null;
    }

    List() {
        return Object.values(Keyboard.getInputSourceManager().inputSources)
            .map(source => source.id).join(', ');
    }

    Get() {
        return Keyboard.getInputSourceManager().currentSource?.id ?? '';
    }

    Set(id) {
        const manager = Keyboard.getInputSourceManager();
        const matches = Object.values(manager.inputSources).filter(source => source.id === id);
        if (matches.length !== 1)
            return [false, 'Input source is missing or ambiguous'];
        matches[0].activate(true);
        return [true, ''];
    }
}

function init() {
    return new Extension();
}
