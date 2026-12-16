# go-erpcgen

Generate Go / TinyGo code using eRPC idl as input.  

* https://github.com/EmbeddedRPC/eRPC
* https://github.com/Seeed-Studio/seeed-ambd-firmware

## Generating rtl8720dn/rpc.go and rpc_server.go

```
$ make
```

This runs `go run . -I testdata/wioterminal-rtl8720dn.idl -server rtl8720dn/rpc_server.go > rtl8720dn/rpc.go`.
The client goes to stdout and `-server file` writes the server, which is only generated when given.
eRPC IDL does not say which side implements an interface, so both are generated for every interface and the consumer picks one.
Both files belong to the same package and TinyGo's linker drops what is not used.

* Client: one method of `*rtl8720dn` per IDL function. IDL enums and structs become Go types.
* Server: `<iface>_handler` (one method per function: `in`/`inout` arguments, returning `out`/`inout` arguments then the result) and `serve_<iface>(h, fid, seq, args, reply)`, which decodes a request, calls `h` and writes the reply message into `reply`. It does not allocate; the godoc of `generateServer` has the argument mapping and the unsupported types.

### testdata/wioterminal-rtl8720dn.idl

The IDL is the `erpc_idl/*.erpc` of Seeed's firmware (commit `46c9e905ec`) with the imports inlined by `testdata/concat_idl.pl`, which needs Perl's `Path::Tiny`.

```
$ git clone https://github.com/Seeed-Studio/seeed-ambd-firmware
$ git -C seeed-ambd-firmware checkout 46c9e905ec
$ cp -r seeed-ambd-firmware/erpc_idl testdata/erpc_idl
$ make idl && make
```

## examples/*

The examples are a rewrite of the code in the following URL to work with TinyGo.  
Right now, it simply enumerates the eRPC calls.  

* https://wiki.seeedstudio.com/Wio-Terminal-Wi-Fi/
* https://github.com/tinygo-org/drivers/tree/release/examples/wifinina

## how to run examples

You can use the wio terminal to try out the code in the examples.  

* https://wiki.seeedstudio.com/Wio-Terminal-Getting-Started/

### run with TinyGo

The examples can be flashed as follows.  
After flashing, open the console and check the result.  

```
$ tinygo flash --target wioterminal --size short ./examples/webclient/
```

### run with Go

First, flash `testdata/wioterminal_passthrough/wioterminal_passthrough.uf2`.  
After that, run the following.  
The first time you run wioterminal after powering it on, the `--init` option is required.  
After that, do not add the `--init` option.  

```
$ go run ./examples/webclient/ --port COM59 --debug --init
```

```
$ go run ./examples/webclient/ --port COM59 --debug
```

It is important to note that the passthrough part is used for relaying, so high-speed and large data transmissions will often fail.  
