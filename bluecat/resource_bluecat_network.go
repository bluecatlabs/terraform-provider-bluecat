// Copyright 2020 BlueCat Networks. All rights reserved

package bluecat

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"terraform-provider-bluecat/bluecat/entities"
	"terraform-provider-bluecat/bluecat/utils"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
)

// ResourceNetwork The IPv4/IPv6 Network
func ResourceNetwork() *schema.Resource {

	return &schema.Resource{
		Create: createNetwork,
		Read:   getNetwork,
		Update: updateNetwork,
		Delete: deleteNetwork,
		CustomizeDiff: func(ctx context.Context, d *schema.ResourceDiff, meta interface{}) error {
			// Next-available mode resolves cidr during Create, so mark as computed at plan time.
			cidr := d.Get("cidr").(string)
			parentBlock := d.Get("parent_block").(string)
			size := d.Get("size").(string)
			if cidr == "" && parentBlock != "" && size != "" {
				d.SetNewComputed("cidr")
			}
			return nil
		},

		Schema: map[string]*schema.Schema{
			"configuration": {
				Type:        schema.TypeString,
				Optional:    true,
				Description: "The Configuration. Creating the Network in the default Configuration if doesn't specify",
			},
			"name": {
				Type:        schema.TypeString,
				Optional:    true,
				Description: "The Network name",
			},
			"cidr": {
				Type:        schema.TypeString,
				Optional:    true,
				Computed:    true,
				Description: "The network address in CIDR format",
				DiffSuppressFunc: func(k, old, new string, d *schema.ResourceData) bool {
					if new != old && new == "" {
						return true
					}
					return new == old
				},
			},
			"reserve_ip": {
				Type:        schema.TypeInt,
				Optional:    true,
				Description: "Reserves the number of IP's for later use",
			},
			"gateway": {
				Type:        schema.TypeString,
				Optional:    true,
				Description: "Give the IP you want to reserve for gateway, by default the first IP gets reserved for gateway",
			},
			"deployment_options": {
				Type:        schema.TypeMap,
				Optional:    true,
				Description: "The deployment options for the network.",
				Elem:        &schema.Schema{Type: schema.TypeString},
			},
			"properties": {
				Type:     schema.TypeString,
				Optional: true,
				StateFunc: func(v interface{}) string {
					return utils.JoinProperties(utils.ParseProperties(v.(string)))
				},
				DiffSuppressFunc: suppressWhenRemoteHasSuperset,
			},
			"template": {
				Type:        schema.TypeString,
				Optional:    true,
				Description: "IPv4 Template",
			},
			"parent_block": {
				Type:        schema.TypeString,
				Optional:    true,
				Description: "The parent block of the network in CIDR format",
			},
			"size": {
				Type:        schema.TypeString,
				Optional:    true,
				Description: "The size of the network expressed in the power of 2",
			},
			"allocated_id": {
				Type:        schema.TypeString,
				Optional:    true,
				Description: "The allocated id of the next available network",
				DiffSuppressFunc: func(k, old, new string, d *schema.ResourceData) bool {
					return old != ""
				},
			},
			"ip_version": {
				Type:        schema.TypeString,
				Optional:    true,
				Description: "Network IP version: ipv4 or ipv6",
			},
		},
		Importer: &schema.ResourceImporter{
			State: resourceImporter,
		},
	}
}

// createNetwork Create the new IPv4/IPv6 Network
func createNetwork(d *schema.ResourceData, m interface{}) error {

	objMgr := GetObjManager(m)

	network := entities.Network{}
	if !network.InitNetwork(d) {
		log.Error(network.InitError)
		return fmt.Errorf("%s", network.InitError)
	}
	log.Debugf("Beginning to create Network %s", network.CIDR)

	numReserved := d.Get("reserve_ip").(int)

	var networkAddress string
	if network.CIDR != "" {
		// Create specified network

		networkAddress = strings.Split(network.CIDR, "/")[0]

		var parentBlockCidrNotation string
		block, err := objMgr.GetBlock(network.Configuration, networkAddress, "0", network.IPVersion)
		if block.IPVersion == entities.IPV6 {
			parentBlockCidrNotation = block.GetIPv6BlockFromPropsPrefix()
		}
		if err != nil {
			msg := fmt.Sprintf("Failed to getting the IPv4 Block for (%s): %s", network.CIDR, err)
			log.Error(msg)
			return fmt.Errorf("%s", msg)
		}

		if network.IPVersion == "" || network.IPVersion == entities.IPV4 {
			network.IPVersion = entities.IPV4
			network.BlockAddr = block.AddressCIDR()
		} else if network.IPVersion == entities.IPV6 {
			// we use this since 2000::/3 or FC00::/6 is a default block
			// if there is no any specific block under that block
			network.BlockAddr = parentBlockCidrNotation
		}

		_, err = objMgr.CreateNetwork(network)
		if err != nil {
			msg := fmt.Sprintf("Error creating Network (%s): %s", network.CIDR, err)
			log.Error(msg)
			return fmt.Errorf("%s", msg)
		}

		log.Debugf("Successful to create Network %s", network.CIDR)

	} else if network.IPVersion != entities.IPV6 {
		// Create next available network

		if network.ParentBlock == "" {
			msg := "'parent_block' is a required property to get next available network"
			log.Error(msg)
			return fmt.Errorf("%s", msg)
		}

		sizeNumber, err := strconv.Atoi(network.Size)
		if err != nil || !isPowerOfTwo(sizeNumber) {
			msg := "'size' is a required property and must be power of 2 to get next available network"
			log.Error(msg)
			return fmt.Errorf("%s", msg)
		}

		// Keep the mask the user supplied in parent_block; deriving it from the
		// block GET response is unreliable, which yields a /0 subnet.
		parts := strings.Split(network.ParentBlock, "/")
		if len(parts) > 2 {
			msg := fmt.Sprintf("Invalid parent_block %q: expected 'address' or 'address/cidr'", network.ParentBlock)
			log.Error(msg)
			return fmt.Errorf("%s", msg)
		}
		blockAddress := parts[0]
		blockCIDR := "0"
		if len(parts) == 2 {
			blockCIDR = parts[1]
		}
		network.ParentBlock = blockAddress
		_, err = objMgr.GetBlock(network.Configuration, blockAddress, blockCIDR, network.IPVersion)
		if err != nil {
			msg := fmt.Sprintf("Failed to getting the IPv4 Block for (%s): %s", network.CIDR, err)
			log.Error(msg)
			return fmt.Errorf("%s", msg)
		}
		network.BlockAddr = fmt.Sprintf("%s/%s", blockAddress, blockCIDR)

		_, ref, err := objMgr.CreateNextAvailableNetwork(network)
		if err != nil {
			msg := fmt.Sprintf("Error creating next available Network of Block(%s): %s", network.ParentBlock, err)
			log.Error(msg)
			return fmt.Errorf("%s", msg)
		}

		log.Debugf("Successful to create next available Network of Block %s", d.Get("parent_block"))

		network.CIDR = getObjectFieldValue("CIDR", ref)
		d.Set("cidr", network.CIDR)

		networkAddress = strings.Split(network.CIDR, "/")[0]
	}

	if network.IPVersion == entities.IPV4 {
		// numReserved is now only used for ipv4
		// TODO: Develop this feature in some of the next releases
		if numReserved > 0 {
			log.Debugf("Reserving %d IP Addresses on the Network %s", numReserved, network.CIDR)
			for i := 0; i < numReserved; i++ {
				_, err := objMgr.ReserveIPAddress(network.Configuration, networkAddress, network.IPVersion)
				if err != nil {
					msg := fmt.Sprintf("Reservation IP Address failed in network %s:%s", network.CIDR, err)
					log.Error(msg)
					return fmt.Errorf("%s", msg)
				}
			}
		}
	}
	err := utils.CreateDeploymentOptions(objMgr, entities.DeploymentOption{
		Configuration: network.Configuration,
		ResourceType:  "network",
		ResourceRef:   network.CIDR,
		IPVersion:     network.IPVersion,
	}, utils.ExpandStringMap(d.Get("deployment_options")))
	if err != nil {
		return fmt.Errorf("creating deployment options on Network (%s) failed: %w", network.CIDR, err)
	}
	return getNetwork(d, m)
}

// getNetwork Get the IPv4/IPv6 Network
func getNetwork(d *schema.ResourceData, m interface{}) error {

	objMgr := GetObjManager(m)

	var address, cidr, cidrStr, ipVersion string
	var err error
	if d.Id() != "" {
		address, cidrStr, err = resourceServiceParseId(d.Id())
		cidr = fmt.Sprintf("%s/%s", address, cidrStr)
	}

	if err != nil {
		return err
	}
	log.Debugf("Beginning to get Network %s", d.Get("cidr"))
	configuration := d.Get("configuration").(string)
	if cidr == "" {
		cidr = d.Get("cidr").(string)
	}
	d.Set("cidr", cidr)
	//cidrStr, err = strconv.Atoi(cidrStr)

	parentBlock := d.Get("parent_block").(string)
	allocatedId := d.Get("allocated_id").(string)
	if parentBlock != "" {
		ipVersion = getIpVersion(d, strings.Split(parentBlock, "/")[0])
	} else {
		if cidr != "" {
			address = strings.Split(cidr, "/")[0]
		}
		ipVersion = getIpVersion(d, address)
	}
	if ipVersion == entities.IPV6 {
		d.Set("ip_version", ipVersion)
	}

	networkEntity := entities.Network{}
	if !networkEntity.InitNetwork(d) {
		log.Error(networkEntity.InitError)
		return fmt.Errorf("%s", networkEntity.InitError)
	}

	var network *entities.Network
	var getNetworkError error
	if networkEntity.CIDR != "" {
		network, getNetworkError = objMgr.GetNetwork(&networkEntity)
		if getNetworkError != nil {
			if utils.IsNotFoundErr(getNetworkError) {
				if d.Id() != "" {
					// If the record is missing remotely, remove from state so Terraform plans a create.
					log.Warnf("Network %q not found; removing from state to trigger recreation", d.Id())
					d.SetId("")
					return nil
				}
				// If we don't have an ID yet (e.g., during import resolution) surface the not-found
				return fmt.Errorf("Network %s not found: %w", cidr, getNetworkError)
			}
			// Any other error is a real failure
			return fmt.Errorf("Getting Network %s failed: %w", cidr, getNetworkError)
		}
	} else if allocatedId != "" && parentBlock != "" {
		network, err = objMgr.GetNetworkByAllocatedId(configuration, parentBlock, allocatedId)
		if err != nil {
			msg := fmt.Sprintf("Getting Network in block %s failed: %s", parentBlock, err)
			log.Error(msg)
			return fmt.Errorf("%s", msg)
		}
	}

	// --- Parse both server and config properties ---
	bamProps := utils.ParseProperties(network.Properties)
	cfgProps := utils.ParseProperties(d.Get("properties").(string))

	// --- Filter server properties using keys from config ---
	filteredProperties := utils.FilterProperties(bamProps, cfgProps)
	deploymentOptions, err := utils.ReadDeploymentOptions(objMgr, entities.DeploymentOption{
		Configuration: configuration,
		ResourceType:  "network",
		ResourceRef:   network.CIDR,
		IPVersion:     network.IPVersion,
	}, utils.ExpandStringMap(d.Get("deployment_options")))
	if err != nil {
		return fmt.Errorf("getting deployment options on Network %s failed: %w", network.CIDR, err)
	}

	d.SetId(network.CIDR)
	d.Set("cidr", network.CIDR)
	d.Set("properties", utils.JoinProperties(filteredProperties))
	d.Set("deployment_options", utils.FlattenStringMap(deploymentOptions))
	log.Debugf("Completed getting Network %s", d.Get("cidr"))
	return nil
}

// updateNetwork Update the existing IPv4/IPv6 Network
func updateNetwork(d *schema.ResourceData, m interface{}) error {

	objMgr := GetObjManager(m)

	network := entities.Network{}
	if !network.InitNetwork(d) {
		log.Error(network.InitError)
		return fmt.Errorf("%s", network.InitError)
	}
	log.Debugf("Beginning to update Network %s", network.CIDR)

	_, err := objMgr.UpdateNetwork(network)
	if err != nil {
		msg := fmt.Sprintf("Error updating Network (%s): %s", network.CIDR, err)
		log.Error(msg)
		return fmt.Errorf("%s", msg)
	}
	currentRaw, newRaw := d.GetChange("deployment_options")
	err = utils.UpdateDeploymentOptionsForTarget(objMgr, entities.DeploymentOption{
		Configuration: network.Configuration,
		ResourceType:  "network",
		ResourceRef:   network.CIDR,
		IPVersion:     network.IPVersion,
	}, currentRaw, newRaw)
	if err != nil {
		return fmt.Errorf("updating deployment options on Network (%s) failed: %w", network.CIDR, err)
	}
	log.Debugf("Completed to update Network %s", network.CIDR)
	return getNetwork(d, m)
}

// deleteNetwork Delete the IPv4/IPv6 Network
func deleteNetwork(d *schema.ResourceData, m interface{}) error {

	objMgr := GetObjManager(m)

	network := entities.Network{}
	if !network.InitNetwork(d) {
		log.Error(network.InitError)
		return fmt.Errorf("%s", network.InitError)
	}
	log.Debugf("Beginning to delete Network %s", network.CIDR)

	_, err := objMgr.DeleteNetwork(network)
	if err != nil {
		msg := fmt.Sprintf("Delete Network %s failed: %s", network.CIDR, err)
		log.Error(msg)
		return fmt.Errorf("%s", msg)
	}
	d.SetId("")
	log.Debugf("Deletion of Network complete ")
	return nil
}

func isPowerOfTwo(number int) bool {
	return (number != 0) && (number&(number-1) == 0)
}

func getObjectFieldValue(fieldName, ref string) (val string) {

	object := entities.Network{}
	json.Unmarshal([]byte(ref), &object)

	r := reflect.ValueOf(&object)
	f := reflect.Indirect(r).FieldByName(fieldName)
	if (f != reflect.Value{} && f.String() != "") {
		return f.String()
	}

	return utils.GetPropertyValue(fieldName, object.Properties)
}
