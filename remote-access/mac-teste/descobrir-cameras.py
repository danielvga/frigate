#!/usr/bin/env python3
"""Find ONVIF IP cameras on the local network (WS-Discovery).

Uso: python3 descobrir-cameras.py
"""

import re
import socket
import uuid

PROBE = f"""<?xml version="1.0" encoding="UTF-8"?>
<e:Envelope xmlns:e="http://www.w3.org/2003/05/soap-envelope"
  xmlns:w="http://schemas.xmlsoap.org/ws/2004/08/addressing"
  xmlns:d="http://schemas.xmlsoap.org/ws/2005/04/discovery"
  xmlns:dn="http://www.onvif.org/ver10/network/wsdl">
  <e:Header>
    <w:MessageID>uuid:{uuid.uuid4()}</w:MessageID>
    <w:To e:mustUnderstand="true">urn:schemas-xmlsoap-org:ws:2005:04:discovery</w:To>
    <w:Action e:mustUnderstand="true">http://schemas.xmlsoap.org/ws/2005/04/discovery/Probe</w:Action>
  </e:Header>
  <e:Body><d:Probe><d:Types>dn:NetworkVideoTransmitter</d:Types></d:Probe></e:Body>
</e:Envelope>"""


def main() -> None:
    sock = socket.socket(socket.AF_INET, socket.SOCK_DGRAM, socket.IPPROTO_UDP)
    sock.setsockopt(socket.IPPROTO_IP, socket.IP_MULTICAST_TTL, 2)
    sock.settimeout(4)
    sock.sendto(PROBE.encode(), ("239.255.255.250", 3702))

    found: dict[str, list[str]] = {}
    try:
        while True:
            data, (ip, _) = sock.recvfrom(65535)
            text = data.decode(errors="ignore")
            xaddrs = re.findall(r"<[^>]*XAddrs>([^<]+)<", text)
            scopes = re.findall(r"onvif://www\.onvif\.org/(?:name|hardware)/([^\s<]+)", text)
            found[ip] = [", ".join(xaddrs), " ".join(scopes)]
    except TimeoutError:
        pass

    if not found:
        print("Nenhuma câmera ONVIF respondeu. Verifique se o ONVIF está ligado na câmera.")
        return
    print(f"{len(found)} câmera(s) encontrada(s):\n")
    for ip, (xaddr, info) in sorted(found.items()):
        print(f"  {ip}  {info}")
        print(f"      ONVIF: {xaddr}")
    print("\nNo painel, use Adicionar câmera com o IP acima, usuário e senha da câmera.")


if __name__ == "__main__":
    main()
