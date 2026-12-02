package rt

// ScriptgoOverrides is embedded in a class the program replaces members of at run
// time: a method assigned on an instance (client.send = fn) or spied on
// (vi.spyOn(storage, "delete")), and a plain object standing in for an
// instance (obj as unknown as AgentSession). The converter embeds it only
// in classes where it finds such code, and the hooked members check it
// before running their own body.
type ScriptgoOverrides struct {
	members map[string]Value
	fake    bool
}

// OverrideGet is the member a program put in place of name.
func (o *ScriptgoOverrides) OverrideGet(name string) (Value, bool) {
	v, ok := o.members[name]
	return v, ok
}

// OverrideSet replaces the member name of this instance.
func (o *ScriptgoOverrides) OverrideSet(name string, v Value) {
	if o.members == nil {
		o.members = map[string]Value{}
	}
	o.members[name] = v
}

// MarkFake records that the instance was made from a plain object: members
// the object did not have are missing, as they are on the object in
// JavaScript, not the class's.
func (o *ScriptgoOverrides) MarkFake() { o.fake = true }

// IsFake reports an instance made from a plain object.
func (o *ScriptgoOverrides) IsFake() bool { return o.fake }

// MissingMethod throws the TypeError calling a method a plain object
// standing in for an instance does not have.
func MissingMethod(name string) {
	Throw(NewTypeError("this." + name + " is not a function"))
}
